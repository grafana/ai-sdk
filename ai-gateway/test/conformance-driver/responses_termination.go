//go:build !conformance_legacy

package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/option"
	"github.com/openai/openai-go/v4/packages/ssestream"
	"github.com/openai/openai-go/v4/responses"
)

const responsesWireLimit = 128 * 1024

type responsesTerminationBody struct {
	io.ReadCloser
	wire strings.Builder
	end  string
}

func (b *responsesTerminationBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if b.wire.Len()+n > responsesWireLimit {
		b.end = "limit"
		return 0, errors.New("responses terminal wire exceeded capture limit")
	}
	_, _ = b.wire.Write(p[:n])
	if err == io.EOF {
		b.end = "eof"
	} else if err != nil {
		b.end = "interrupted"
	}
	return n, err
}

type responsesSDKOutcomeKind string

const (
	responsesSDKEOF            responsesSDKOutcomeKind = "eof"
	responsesSDKHTTPError      responsesSDKOutcomeKind = "http-error"
	responsesSDKStreamError    responsesSDKOutcomeKind = "stream-error"
	responsesSDKAborted        responsesSDKOutcomeKind = "aborted"
	responsesSDKTransportError responsesSDKOutcomeKind = "transport-error"
)

type responsesSDKOutcome struct {
	Kind    responsesSDKOutcomeKind `json:"kind"`
	Status  int                     `json:"status,omitempty"`
	Code    string                  `json:"code,omitempty"`
	Message string                  `json:"message,omitempty"`
}

type responsesTerminalKind string

const (
	responsesTerminalFailed     responsesTerminalKind = "response.failed"
	responsesTerminalIncomplete responsesTerminalKind = "response.incomplete"
	responsesTerminalCompleted  responsesTerminalKind = "response.completed"
)

type responsesSDKTerminal struct {
	Kind   responsesTerminalKind    `json:"kind"`
	Status responses.ResponseStatus `json:"status"`
}

type responsesTerminationCapture struct {
	Status         int                   `json:"status"`
	Media          string                `json:"media"`
	Wire           string                `json:"wire"`
	WireEnd        string                `json:"wireEnd"`
	Events         []json.RawMessage     `json:"events"`
	SDK            responsesSDKOutcome   `json:"sdk"`
	SDKTerminal    *responsesSDKTerminal `json:"sdkTerminal,omitempty"`
	AbortTriggered bool                  `json:"abortTriggered"`
}

func observeResponsesTermination(ctx context.Context, cancel context.CancelFunc, client openai.Client, request json.RawMessage, mode string) (responsesTerminationCapture, error) {
	out := responsesTerminationCapture{Events: []json.RawMessage{}, SDK: responsesSDKOutcome{Kind: responsesSDKEOF}}
	if mode != "observe" && mode != "cancel" {
		return out, errors.New("unknown responses termination mode")
	}
	var body *responsesTerminationBody
	inspect := option.WithMiddleware(func(req *http.Request, next option.MiddlewareNext) (*http.Response, error) {
		res, err := next(req)
		if res != nil && res.Body != nil {
			out.Status, out.Media = res.StatusCode, res.Header.Get("Content-Type")
			body = &responsesTerminationBody{ReadCloser: res.Body, end: "unread"}
			res.Body = body
		}
		return res, err
	})
	stream := client.Responses.NewStreaming(ctx, responses.ResponseNewParams{}, inspect, option.WithRequestBody("application/json", []byte(request)))
	for stream.Next() {
		chunk := stream.Current()
		out.Events = append(out.Events, json.RawMessage(chunk.RawJSON()))
		switch event := chunk.AsAny().(type) {
		case responses.ResponseTextDeltaEvent:
			if mode == "cancel" && !out.AbortTriggered {
				out.AbortTriggered = true
				cancel()
			}
		case responses.ResponseFailedEvent:
			out.SDKTerminal = &responsesSDKTerminal{responsesTerminalFailed, event.Response.Status}
		case responses.ResponseIncompleteEvent:
			out.SDKTerminal = &responsesSDKTerminal{responsesTerminalIncomplete, event.Response.Status}
		case responses.ResponseCompletedEvent:
			out.SDKTerminal = &responsesSDKTerminal{responsesTerminalCompleted, event.Response.Status}
		}
	}
	if err := stream.Close(); err != nil {
		return out, err
	}
	if body == nil || body.end == "limit" {
		return out, errors.New("responses terminal wire missing or exceeded capture limit")
	}
	out.Wire, out.WireEnd = body.wire.String(), body.end
	if err := stream.Err(); err != nil {
		var apiErr *openai.Error
		var streamErr *ssestream.StreamError
		switch {
		case errors.As(err, &apiErr):
			out.SDK = responsesSDKOutcome{Kind: responsesSDKHTTPError, Status: apiErr.StatusCode, Code: apiErr.Code, Message: apiErr.Message}
		case errors.As(err, &streamErr):
			var envelope struct {
				Error struct {
					Code string `json:"code"`
				} `json:"error"`
			}
			if err := json.Unmarshal(streamErr.Event.Data, &envelope); err != nil {
				return out, err
			}
			out.SDK = responsesSDKOutcome{Kind: responsesSDKStreamError, Code: envelope.Error.Code}
		case errors.Is(err, context.Canceled) && out.AbortTriggered:
			out.SDK.Kind = responsesSDKAborted
		case errors.Is(err, io.ErrUnexpectedEOF):
			out.SDK.Kind = responsesSDKTransportError
		default:
			return out, err
		}
	}
	return out, nil
}
