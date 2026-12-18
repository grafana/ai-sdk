package anthropic

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync"

	sdk "github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/packages/ssestream"
	"github.com/grafana/ai-sdk/internal/streamrecover"
	"github.com/grafana/ai-sdk/provider"
)

const (
	maxPreflightFrames = 64
	maxPreflightBytes  = 1 << 20
)

type messageStreamItem struct {
	event *sdk.BetaRawMessageStreamEventUnion
	err   error
	// errorFrame marks an Anthropic error event: it is reported and reading
	// continues, unlike transport and decoding failures which end the stream.
	errorFrame bool
	decodeErr  bool
	rawValue   json.RawMessage
	hasRaw     bool
	ping       bool
	frameBytes int
}

func pumpMessageStream(ctx context.Context, response *http.Response, includeRaw, includePings bool) <-chan messageStreamItem {
	items := make(chan messageStreamItem, 64)
	go func() {
		defer close(items)
		send := func(item messageStreamItem) bool {
			select {
			case items <- item:
				return true
			case <-ctx.Done():
				return false
			}
		}
		defer streamrecover.Recover(func() { send(messageStreamItem{err: streamrecover.ErrPanic}) })
		decoder := ssestream.NewDecoder(response)
		if decoder == nil {
			send(messageStreamItem{err: errors.New("anthropic: missing stream response")})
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
			if len(frame.Data) == 0 && frame.Type == "" {
				continue
			}
			item := messageStreamItem{hasRaw: includeRaw && len(frame.Data) > 0, frameBytes: len(frame.Data)}
			if includeRaw && json.Valid(frame.Data) {
				item.rawValue = append(json.RawMessage(nil), frame.Data...)
			}
			if frame.Type == "error" {
				if response.Request == nil {
					item.err = fmt.Errorf("received error while streaming: %s", frame.Data)
				} else {
					apiErr := &sdk.Error{StatusCode: response.StatusCode, Request: response.Request, Response: response, RequestID: response.Header.Get("request-id"), WorkspaceID: response.Header.Get("anthropic-workspace-id")}
					if err := apiErr.UnmarshalJSON(frame.Data); err != nil {
						item.err = fmt.Errorf("anthropic: decoding stream error: %w", err)
					} else {
						item.err = apiErr
					}
				}
				item.errorFrame = true
				if !send(item) {
					return
				}
				continue
			}
			switch frame.Type {
			case string(provider.PartPing), "":
				if includePings {
					var envelope struct {
						Type provider.StreamPartType `json:"type"`
					}
					item.ping = json.Unmarshal(data, &envelope) == nil && envelope.Type == provider.PartPing
				}
			case "message", "message_start", "message_delta", "message_stop", "content_block_start", "content_block_delta", "content_block_stop":
				var event sdk.BetaRawMessageStreamEventUnion
				if err := json.Unmarshal(frame.Data, &event); err != nil {
					item.err = fmt.Errorf("anthropic: decoding stream event: %w", err)
					item.decodeErr = true
				} else {
					item.event = &event
					item.ping = includePings && frame.Type == "message" && event.Type == string(provider.PartPing)
				}
			}
			if !send(item) || item.err != nil {
				return
			}
		}
		if err := decoder.Err(); err != nil {
			send(messageStreamItem{err: err})
		}
	}()
	return items
}

func preflightMessageStream(ctx context.Context, items <-chan messageStreamItem, body any) ([]messageStreamItem, error) {
	var buffered []messageStreamItem
	var frames, frameBytes int
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case item, ok := <-items:
			if !ok {
				return buffered, nil
			}
			if item.frameBytes > 0 {
				frames++
				frameBytes += item.frameBytes
				if frames > maxPreflightFrames || frameBytes > maxPreflightBytes {
					retryable := false
					return nil, provider.NewAPICallError(provider.APICallErrorOptions{Message: "anthropic: stream startup buffer limit exceeded", IsRetryable: &retryable})
				}
			}
			if item.err != nil {
				return nil, wrapInitialStreamError(item.err, body)
			}
			if item.hasRaw || item.ping || item.event != nil {
				buffered = append(buffered, item)
			}
			if item.event != nil {
				return buffered, nil
			}
		}
	}
}
