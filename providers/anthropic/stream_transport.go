package anthropic

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"

	sdk "github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/grafana/ai-sdk/internal/sse"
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
	items := make(chan messageStreamItem)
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
		if response == nil || response.Body == nil {
			send(messageStreamItem{err: errors.New("anthropic: missing stream response")})
			return
		}
		body := response.Body
		closeBody := sync.OnceFunc(func() { streamrecover.Close(body) })
		stopClose := context.AfterFunc(ctx, closeBody)
		defer func() { stopClose(); closeBody() }()
		reader := sse.NewBoundedReader(body, sse.DefaultMaxEventSize)
		for {
			frame, err := reader.NextEvent()
			if err != nil {
				closeBody()
				if err != io.EOF {
					send(messageStreamItem{err: err})
				}
				return
			}
			data := bytes.TrimSpace(frame.Data)
			if bytes.Equal(data, []byte("[DONE]")) {
				return
			}
			item := messageStreamItem{hasRaw: includeRaw && frame.Data != nil, frameBytes: len(frame.Data)}
			if item.hasRaw && json.Valid(frame.Data) {
				item.rawValue = json.RawMessage(frame.Data)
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
			if errors.Is(item.err, sse.ErrEventTooLarge) {
				return append(buffered, item), nil
			}
			if item.err != nil {
				return nil, wrapInitialStreamError(item.err, body)
			}
			if item.hasRaw || item.ping || item.event != nil {
				buffered = append(buffered, item)
			}
			frames++
			frameBytes += item.frameBytes
			if item.event != nil || frames >= maxPreflightFrames || frameBytes >= maxPreflightBytes {
				return buffered, nil
			}
		}
	}
}
