package openai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/grafana/ai-sdk/internal/sse"
	"github.com/grafana/ai-sdk/internal/streamrecover"
	"github.com/grafana/ai-sdk/provider"
	"github.com/openai/openai-go/v4/packages/ssestream"
	"github.com/openai/openai-go/v4/responses"
)

const (
	acceptedStreamErrorGrace = 50 * time.Millisecond
	maxPreflightFrames       = 64
	maxPreflightBytes        = 1 << 20
	maxResponsesEventSize    = 512 * 1024 * 1024
)

type responseStreamItem struct {
	event       *responses.ResponseStreamEventUnion
	err         error
	startupErr  error
	recoverable bool
	rawValue    json.RawMessage
	hasRaw      bool
	frameBytes  int
}

func pumpResponseStream(ctx context.Context, response *http.Response, requestErr error, includeRaw bool, maxEventSize int) <-chan responseStreamItem {
	items := make(chan responseStreamItem)
	go func() {
		defer close(items)
		send := func(item responseStreamItem) bool {
			select {
			case items <- item:
				return true
			case <-ctx.Done():
				return false
			}
		}
		defer streamrecover.Recover(func() { send(responseStreamItem{err: streamrecover.ErrPanic}) })
		if requestErr != nil {
			send(responseStreamItem{err: requestErr})
			return
		}
		if response == nil || response.Body == nil {
			send(responseStreamItem{err: errors.New("openai: missing stream response")})
			return
		}
		body := response.Body
		closeBody := sync.OnceFunc(func() { streamrecover.Close(body) })
		stopClose := context.AfterFunc(ctx, closeBody)
		defer func() { stopClose(); closeBody() }()
		reader := sse.NewBoundedReader(body, maxEventSize)
		for {
			frame, err := reader.NextEvent()
			if err != nil {
				closeBody()
				if err != io.EOF {
					send(responseStreamItem{err: err})
				}
				return
			}
			data := bytes.TrimSpace(frame.Data)
			if bytes.Equal(data, []byte("[DONE]")) {
				return
			}
			if frame.Data == nil {
				if !send(responseStreamItem{}) {
					return
				}
				continue
			}
			item := responseStreamItem{hasRaw: includeRaw, frameBytes: len(frame.Data)}
			var event responses.ResponseStreamEventUnion
			err = json.Unmarshal(frame.Data, &event)
			if includeRaw && (err == nil || json.Valid(frame.Data)) {
				item.rawValue = json.RawMessage(frame.Data)
			}
			if err != nil {
				item.err = fmt.Errorf("openai: decoding stream event: %w", err)
				item.recoverable = true
				if !send(item) {
					return
				}
				continue
			}
			var envelope struct {
				Error json.RawMessage `json:"error"`
			}
			if json.Unmarshal(frame.Data, &envelope) == nil && len(envelope.Error) > 0 && string(envelope.Error) != "null" {
				streamErr := &ssestream.StreamError{Message: "received error while streaming: " + string(envelope.Error), Event: ssestream.Event{Type: frame.Type, Data: frame.Data}}
				if event.Type != "error" {
					item.err = streamErr
					send(item)
					return
				}
				item.startupErr = streamErr
			}
			item.event = &event
			if !send(item) {
				return
			}
		}
	}()
	return items
}

func preflightResponseStream(ctx context.Context, items <-chan responseStreamItem, requestBody responses.ResponseNewParams, response *http.Response) ([]responseStreamItem, error) {
	var buffered []responseStreamItem
	var frames, frameBytes int
	var timer *time.Timer
	var grace <-chan time.Time

	for {
		if err := ctx.Err(); err != nil {
			drainResponseStream(items)
			return nil, err
		}
		var (
			item responseStreamItem
			ok   bool
		)
		select {
		case item, ok = <-items:
		case <-grace:
		case <-ctx.Done():
		}

		if err := ctx.Err(); err != nil {
			drainResponseStream(items)
			return nil, err
		}
		if !ok {
			return buffered, nil
		}
		if item.recoverable || errors.Is(item.err, sse.ErrEventTooLarge) {
			return append(buffered, item), nil
		}
		if item.err != nil {
			if errors.Is(item.err, context.Canceled) || errors.Is(item.err, context.DeadlineExceeded) || errors.Is(item.err, streamrecover.ErrPanic) {
				return nil, item.err
			}
			return nil, wrapStreamTransportError(item.err, requestBody, response, false)
		}
		if item.startupErr != nil {
			drainResponseStream(items)
			return nil, wrapStreamTransportError(item.startupErr, requestBody, response, false)
		}
		if item.event != nil {
			if apiErr := openAIStreamEventError(*item.event, requestBody, response); apiErr != nil {
				drainResponseStream(items)
				return nil, apiErr
			}
			buffered = append(buffered, item)
		}
		frames++
		frameBytes += item.frameBytes
		if frames >= maxPreflightFrames || frameBytes >= maxPreflightBytes {
			return buffered, nil
		}

		if item.event == nil {
			continue
		}
		switch item.event.Type {
		case "response.in_progress":
			if timer == nil {
				timer = time.NewTimer(acceptedStreamErrorGrace)
				defer timer.Stop()
				grace = timer.C
				continue
			}
		case "response.created", "response.failed", "error", "unknown_chunk":
		default:
			return buffered, nil
		}
		if timer != nil {
			timer.Reset(acceptedStreamErrorGrace)
		}
	}
}

func drainResponseStream(items <-chan responseStreamItem) {
	go func() {
		for range items {
		}
	}()
}

func wrapStreamTransportError(err error, requestBody responses.ResponseNewParams, response *http.Response, handedOff bool) *provider.APICallError {
	var streamErr *ssestream.StreamError
	if errors.As(err, &streamErr) {
		if opts, ok := openAIStreamErrorOptions(streamErr.Event.Data, "error", requestBody, response); ok {
			if handedOff {
				apiErr, _ := classifyLateOpenAIStreamError(streamErr.Event.Data, "error", opts)
				return apiErr
			}
			return provider.NewAPICallError(opts)
		}
	}
	wrapped := wrapAPIError(err, requestBody)
	if apiErr, ok := wrapped.(*provider.APICallError); ok {
		return apiErr
	}
	requestJSON, _ := json.Marshal(requestBody)
	responseURL, headers := openAIResponseContext(response)
	if responseURL == "" {
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			responseURL = urlErr.URL
		}
	}
	retryable := !errors.Is(err, sse.ErrEventTooLarge)
	opts := provider.APICallErrorOptions{
		Message:           err.Error(),
		URL:               responseURL,
		RequestBodyValues: requestJSON,
		ResponseHeaders:   headers,
		IsRetryable:       &retryable,
		Cause:             err,
	}
	if handedOff && streamErr != nil {
		apiErr, _ := classifyLateOpenAIStreamError(streamErr.Event.Data, "error", opts)
		return apiErr
	}
	return provider.NewAPICallError(opts)
}

func openAIStreamEventError(event responses.ResponseStreamEventUnion, requestBody responses.ResponseNewParams, response *http.Response) *provider.APICallError {
	if event.Type != "error" && event.Type != "response.failed" {
		return nil
	}
	return openAIStreamRawError(json.RawMessage(event.RawJSON()), event.Type, requestBody, response)
}

func openAIStreamRawError(raw json.RawMessage, eventType string, requestBody responses.ResponseNewParams, response *http.Response) *provider.APICallError {
	opts, ok := openAIStreamErrorOptions(raw, eventType, requestBody, response)
	if !ok {
		return nil
	}
	return provider.NewAPICallError(opts)
}

func openAIStreamErrorOptions(raw json.RawMessage, eventType string, requestBody responses.ResponseNewParams, response *http.Response) (provider.APICallErrorOptions, bool) {
	var frame map[string]any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&frame); err != nil {
		return provider.APICallErrorOptions{}, false
	}
	if value, ok := frame["type"].(string); ok && value != "" {
		eventType = value
	}
	var details map[string]any
	if eventType == "response.failed" {
		responseValue, _ := frame["response"].(map[string]any)
		details, _ = responseValue["error"].(map[string]any)
	} else if nested, ok := frame["error"].(map[string]any); ok {
		details = nested
	} else {
		details = frame
	}
	if details == nil {
		return provider.APICallErrorOptions{}, false
	}
	message, _ := details["message"].(string)
	if message == "" {
		return provider.APICallErrorOptions{}, false
	}

	code, errorType := details["code"], details["type"]
	var retryable *bool
	if code == "insufficient_quota" || (eventType != "response.failed" && errorType == "insufficient_quota") {
		retryable = new(false)
	}
	requestJSON, _ := json.Marshal(requestBody)
	url, headers := openAIResponseContext(response)
	return provider.APICallErrorOptions{
		Message:           message,
		URL:               url,
		RequestBodyValues: requestJSON,
		StatusCode:        openAIStreamErrorStatus(code, errorType),
		ResponseHeaders:   headers,
		ResponseBody:      string(raw),
		IsRetryable:       retryable,
		Data:              append(json.RawMessage(nil), raw...),
	}, true
}

func openAIResponseContext(response *http.Response) (string, map[string][]string) {
	if response == nil {
		return "", nil
	}
	var url string
	if response.Request != nil && response.Request.URL != nil {
		url = response.Request.URL.String()
	}
	return url, response.Header.Clone()
}

func openAIStreamErrorStatus(code, errorType any) int {
	if numeric, ok := numericHTTPStatus(code); ok {
		return numeric
	}
	discriminator := strings.ToLower(fmt.Sprintf("%v %v", code, errorType))
	switch {
	case strings.Contains(discriminator, "insufficient_quota"), strings.Contains(discriminator, "rate_limit"):
		return 429
	case strings.Contains(discriminator, "authentication"):
		return 401
	case strings.Contains(discriminator, "permission"):
		return 403
	case strings.Contains(discriminator, "not_found"):
		return 404
	case strings.Contains(discriminator, "invalid"), strings.Contains(discriminator, "bad_request"), strings.Contains(discriminator, "context_length"):
		return 400
	case strings.Contains(discriminator, "overload"):
		return 503
	case strings.Contains(discriminator, "timeout"):
		return 504
	default:
		return 500
	}
}

func numericHTTPStatus(value any) (int, bool) {
	var status int
	switch value := value.(type) {
	case json.Number:
		n, err := value.Float64()
		if err != nil || n < 400 || n > 599 || float64(int(n)) != n {
			return 0, false
		}
		status = int(n)
	case string:
		parsed, err := strconv.Atoi(value)
		if err != nil || len(value) != 3 {
			return 0, false
		}
		status = parsed
	default:
		return 0, false
	}
	return status, status >= 400 && status <= 599
}
