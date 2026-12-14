package openai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/grafana/ai-sdk/internal/streamrecover"
	"github.com/grafana/ai-sdk/provider"
	"github.com/openai/openai-go/v3/packages/ssestream"
	"github.com/openai/openai-go/v3/responses"
)

const (
	acceptedStreamErrorGrace = 50 * time.Millisecond
	maxPreflightFrames       = 64
	maxPreflightBytes        = 1 << 20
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

func pumpResponseStream(ctx context.Context, response *http.Response, requestErr error, includeRaw bool) <-chan responseStreamItem {
	items := make(chan responseStreamItem, 64)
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
		decoder := ssestream.NewDecoder(response)
		if decoder == nil {
			send(responseStreamItem{err: errors.New("openai: missing stream response")})
			return
		}
		var closeOnce sync.Once
		closeDecoder := func() { closeOnce.Do(func() { streamrecover.Close(decoder) }) }
		stopClose := context.AfterFunc(ctx, closeDecoder)
		defer func() { stopClose(); closeDecoder() }()
		for decoder.Next() {
			frame := decoder.Event()
			data := bytes.TrimSpace(frame.Data)
			if bytes.Equal(data, []byte("[DONE]")) {
				return
			}
			if len(frame.Data) == 0 {
				continue
			}
			item := responseStreamItem{hasRaw: includeRaw, frameBytes: len(frame.Data)}
			if includeRaw && json.Valid(frame.Data) {
				item.rawValue = append(json.RawMessage(nil), frame.Data...)
			}
			var event responses.ResponseStreamEventUnion
			if err := json.Unmarshal(frame.Data, &event); err != nil {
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
				streamErr := &ssestream.StreamError{Message: "received error while streaming: " + string(envelope.Error), Event: frame}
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
		if err := decoder.Err(); err != nil {
			send(responseStreamItem{err: err})
		}
	}()
	return items
}

func preflightResponseStream(ctx context.Context, items <-chan responseStreamItem, requestBody responses.ResponseNewParams, response *http.Response) ([]responseStreamItem, error) {
	var buffered []responseStreamItem
	var frames, frameBytes int
	accepted := false
	if err := ctx.Err(); err != nil {
		drainResponseStream(items)
		return nil, err
	}

	for {
		if err := ctx.Err(); err != nil {
			drainResponseStream(items)
			return nil, err
		}
		var (
			item responseStreamItem
			ok   bool
		)
		if accepted {
			timer := time.NewTimer(acceptedStreamErrorGrace)
			select {
			case item, ok = <-items:
				if !timer.Stop() {
					select {
					case <-timer.C:
					default:
					}
				}
			case <-timer.C:
				if err := ctx.Err(); err != nil {
					drainResponseStream(items)
					return nil, err
				}
				return buffered, nil
			case <-ctx.Done():
				if !timer.Stop() {
					select {
					case <-timer.C:
					default:
					}
				}
				drainResponseStream(items)
				return nil, ctx.Err()
			}
		} else {
			select {
			case item, ok = <-items:
			case <-ctx.Done():
				drainResponseStream(items)
				return nil, ctx.Err()
			}
		}

		if err := ctx.Err(); err != nil {
			drainResponseStream(items)
			return nil, err
		}
		if !ok {
			return buffered, nil
		}
		if item.frameBytes > 0 {
			frames++
			frameBytes += item.frameBytes
			if frames > maxPreflightFrames || frameBytes > maxPreflightBytes {
				retryable := false
				return nil, provider.NewAPICallError(provider.APICallErrorOptions{Message: "openai: stream startup buffer limit exceeded", IsRetryable: &retryable})
			}
		}
		if item.recoverable {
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
		if item.event == nil {
			continue
		}
		event := *item.event
		if apiErr := openAIStreamEventError(event, requestBody, response); apiErr != nil {
			drainResponseStream(items)
			return nil, apiErr
		}
		buffered = append(buffered, item)

		switch event.Type {
		case "response.created":
		case "response.in_progress":
			accepted = true
		case "response.failed", "error":
		case "unknown_chunk":
		default:
			return buffered, nil
		}
	}
}

func drainResponseStream(items <-chan responseStreamItem) {
	go func() {
		for range items {
		}
	}()
}

func wrapStreamTransportError(err error, requestBody responses.ResponseNewParams, response *http.Response, handedOff bool) error {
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
	retryable := true
	opts := provider.APICallErrorOptions{
		Message:           err.Error(),
		URL:               responseURL,
		RequestBodyValues: requestJSON,
		ResponseHeaders:   headers,
		IsRetryable:       &retryable,
		Cause:             err,
	}
	if handedOff && streamErr != nil {
		if _, decodeErr := normalizedOpenAIStreamError(streamErr.Event.Data, "error"); decodeErr != nil {
			opts.Cause = errors.Join(err, decodeErr)
			opts.Stream = &provider.StreamErrorDetails{Origin: provider.StreamErrorDecode}
		}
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
