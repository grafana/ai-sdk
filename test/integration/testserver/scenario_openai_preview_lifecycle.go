package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"time"

	aisdk "github.com/grafana/ai-sdk"
	"github.com/grafana/ai-sdk/provider"
	"github.com/grafana/ai-sdk/providers/openai"
	"github.com/openai/openai-go/v4/option"
)

const (
	previewBaseURL  = "https://responses.invalid/v1"
	previewTool     = "generateImage"
	previewPrompt   = "Hello"
	previewFollowUp = "Continue after the image turn."
)

func init() { registerScenario("openai-preview-lifecycle", handleOpenAIPreviewLifecycle) }

type previewReplay struct {
	first, next string
	abort       bool
	requests    []map[string]json.RawMessage
}

func (p *previewReplay) RoundTrip(r *http.Request) (*http.Response, error) {
	stage := len(p.requests)
	if r.Method != http.MethodPost || r.URL.String() != previewBaseURL+"/responses" || stage > 1 {
		return nil, errors.Join(fmt.Errorf("unexpected Responses request %d: %s %s", stage+1, r.Method, r.URL), r.Body.Close())
	}
	body := make(map[string]json.RawMessage)
	if err := errors.Join(json.NewDecoder(r.Body).Decode(&body), r.Body.Close()); err != nil {
		return nil, fmt.Errorf("reading replay request: %w", err)
	}
	p.requests = append(p.requests, body)
	if string(body["store"]) != "true" || string(body["stream"]) != "true" || body["previous_response_id"] != nil || body["conversation"] != nil {
		return nil, fmt.Errorf("request %d is not a fresh streaming stored-item replay", stage+1)
	}
	var items []struct{ Type, Role, ID string }
	if err := json.Unmarshal(body["input"], &items); err != nil {
		return nil, err
	}
	var imageRefs int
	for _, item := range items {
		switch item.Type {
		case "item_reference":
			if strings.HasPrefix(item.ID, "ig_") {
				imageRefs++
			}
		case "", "message":
			if item.Role == "user" || item.Role == "assistant" {
				continue
			}
			fallthrough
		default:
			return nil, fmt.Errorf("unexpected native input on request %d: %s", stage+1, body["input"])
		}
	}
	wantRefs := 0
	if stage == 1 && !p.abort {
		wantRefs = 1
	}
	if imageRefs != wantRefs {
		return nil, fmt.Errorf("request %d: want %d image item references, got %d: %s", stage+1, wantRefs, imageRefs, body["input"])
	}
	stream := p.first
	if stage == 1 {
		stream = p.next
	}
	responseBody := io.NopCloser(strings.NewReader(stream))
	if stage == 0 && p.abort {
		responseBody = &previewPendingBody{ctx: r.Context(), Reader: strings.NewReader(stream)}
	}
	return &http.Response{StatusCode: http.StatusOK, Request: r, Body: responseBody, Header: http.Header{"Content-Type": {"text/event-stream"}}}, nil
}

type previewPendingBody struct {
	ctx context.Context
	*strings.Reader
}

func (b *previewPendingBody) Read(p []byte) (int, error) {
	if b.Len() != 0 {
		return b.Reader.Read(p)
	}
	<-b.ctx.Done()
	return 0, b.ctx.Err()
}

func (*previewPendingBody) Close() error { return nil }

func previewSSE(lines []string) string { return "data: " + strings.Join(lines, "\n\ndata: ") + "\n\n" }

func handleOpenAIPreviewLifecycle(w http.ResponseWriter, r *http.Request) {
	transcript, err := runOpenAIPreviewLifecycle(r.Context(), r.URL.Query().Get("abort") == "1")
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(transcript)
}

func runOpenAIPreviewLifecycle(ctx context.Context, abort bool) (map[string]any, error) {
	var fixtures struct{ PreviewOnly, NextTurn []json.RawMessage }
	fixture, err := os.ReadFile("fixtures/openai-preview-lifecycle.json")
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(fixture, &fixtures); err != nil {
		return nil, err
	}
	frame := func(events []json.RawMessage) string {
		lines := make([]string, len(events))
		for i, event := range events {
			lines[i] = string(event)
		}
		return previewSSE(lines)
	}
	replay := &previewReplay{abort: abort, next: frame(fixtures.NextTurn)}
	if abort {
		replay.first = frame(fixtures.PreviewOnly)
	} else {
		fixture, err := os.ReadFile("../../conformance/openai/upstream/image-generation/input.chunks.txt")
		if err != nil {
			return nil, err
		}
		replay.first = previewSSE(strings.Split(strings.TrimSuffix(string(fixture), "\n"), "\n"))
	}
	model := openai.NewResponses("offline-test-key", "gpt-5-nano", openai.WithRequestOptions(
		option.WithBaseURL(previewBaseURL), option.WithHTTPClient(&http.Client{Transport: replay}), option.WithMaxRetries(0),
	))
	var localExecutions atomic.Int32
	tools := aisdk.ToolSet{previewTool: {Type: aisdk.UserToolProvider, ID: "openai.image_generation",
		Execute: func(context.Context, json.RawMessage, aisdk.ToolExecutionOptions) (json.RawMessage, error) {
			localExecutions.Add(1)
			return json.RawMessage(`{"result":"unexpected local image"}`), nil
		},
	}}
	start := func(ctx context.Context, messages []provider.Message) *aisdk.StreamTextResult {
		return aisdk.StreamText(ctx, model, aisdk.WithModelMessages(messages...), aisdk.WithTools(tools),
			aisdk.WithMaxRetries(0), aisdk.WithStopWhen(aisdk.StepCountIs(2)),
			aisdk.WithProviderOptions(openai.OpenAIResponsesOptions{Store: new(true)}))
	}
	firstCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	first := start(firstCtx, []provider.Message{provider.UserText(previewPrompt)})
	var state struct {
		Calls    []aisdk.StreamToolCall   `json:"calls"`
		Results  []aisdk.StreamToolResult `json:"results"`
		Aborted  bool                     `json:"aborted"`
		Finished bool                     `json:"finished"`
	}
	var firstErr error
	observePart := aisdk.WithUIMessageStreamMessageMetadata(func(part aisdk.TextStreamPart) json.RawMessage {
		switch part := part.(type) {
		case aisdk.StreamToolCall:
			state.Calls = append(state.Calls, part)
		case aisdk.StreamToolResult:
			state.Results = append(state.Results, part)
		case aisdk.StreamFinish:
			state.Finished = true
		case aisdk.StreamAbort:
			state.Aborted = true
		case aisdk.StreamError:
			firstErr = part.Error
		}
		return nil
	})
	var sse bytes.Buffer
	var chunks []aisdk.UIMessageChunk
	cancelledAfterPreview := false
	for chunk := range first.ToUIMessageStream(aisdk.WithUIMessageStreamGenerateID(func() string { return "assistant-image" }), observePart) {
		chunks = append(chunks, chunk)
		if abort && chunk.Type == aisdk.ChunkToolOutputAvailable && chunk.Preliminary && firstCtx.Err() == nil {
			cancelledAfterPreview = true
			cancel()
		}
		event, err := aisdk.FormatSSEEvent(chunk)
		if err != nil {
			return nil, err
		}
		sse.Write(event)
	}
	if firstErr != nil {
		return nil, fmt.Errorf("first stream: %w", firstErr)
	}
	if len(replay.requests) != 1 || state.Aborted != abort || cancelledAfterPreview != abort || state.Finished == abort {
		return nil, fmt.Errorf("unexpected first stream terminal state: requests=%d aborted=%t finished=%t", len(replay.requests), state.Aborted, state.Finished)
	}
	if localExecutions.Load() != 0 {
		return nil, fmt.Errorf("provider-owned image executed locally %d time(s)", localExecutions.Load())
	}
	input := make(chan aisdk.UIMessageChunk, len(chunks))
	for _, chunk := range chunks {
		input <- chunk
	}
	close(input)
	assistant, err := aisdk.AssembleUIMessage(input)
	if err != nil {
		return nil, err
	}
	persisted, err := json.Marshal(assistant)
	if err != nil {
		return nil, err
	}
	var restored aisdk.UIMessage
	if err := json.Unmarshal(persisted, &restored); err != nil {
		return nil, err
	}
	history := []aisdk.UIMessage{
		{ID: "user-start", Role: provider.RoleUser, Parts: []aisdk.Part{aisdk.TextPart{Text: previewPrompt}}},
		restored,
		{ID: "user-next", Role: provider.RoleUser, Parts: []aisdk.Part{aisdk.TextPart{Text: previewFollowUp}}},
	}
	var opts []aisdk.ConvertOption
	if abort {
		opts = append(opts, aisdk.WithIgnoreIncompleteToolCalls())
	}
	messages, err := aisdk.ConvertToModelMessages(history, opts...)
	if err != nil {
		return nil, err
	}
	second := start(ctx, messages)
	for range second.FullStream() {
	}
	if err := second.Err(); err != nil {
		return nil, fmt.Errorf("fresh turn: %w", err)
	}
	if len(replay.requests) != 2 {
		return nil, fmt.Errorf("expected two native requests, got %d", len(replay.requests))
	}
	out := map[string]any{"stream": state, "sse": sse.String(), "assistant": json.RawMessage(persisted), "restoredMessages": messages, "requests": replay.requests,
		"localExecutions": localExecutions.Load(), "nextText": second.Text(), "nextFinish": second.FinishReason().Unified}
	if !abort {
		steps := first.Steps()
		if len(steps) != 1 {
			return nil, fmt.Errorf("expected one first turn step, got %d", len(steps))
		}
		var contentResults []aisdk.ToolResultContent
		for _, part := range steps[0].Content {
			if result, ok := part.(aisdk.ToolResultContent); ok {
				contentResults = append(contentResults, result)
			}
		}
		out["stepResults"], out["contentResults"], out["responseMessages"] = steps[0].ToolResults, contentResults, first.ResponseMessages()
	}
	return out, nil
}
