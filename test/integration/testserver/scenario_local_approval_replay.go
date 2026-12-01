package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"sync"

	aisdk "github.com/grafana/ai-sdk"
	"github.com/grafana/ai-sdk/provider"
)

func init() {
	registerScenario("local-approval-replay", handleLocalApprovalReplay)
}

type inventoryInput struct {
	SKU string `json:"sku"`
}

type inventoryExecution struct {
	ToolCallID string         `json:"toolCallId"`
	Input      inventoryInput `json:"input"`
}

type localApprovalReplayModel struct {
	simpleTextModel
	prompt     []provider.Message
	calls      int
	wantPrompt any
	emitCalls  bool
	wantAtCall []inventoryExecution
	ledger     func() []inventoryExecution
	reply      string
}

func (m *localApprovalReplayModel) DoStream(_ context.Context, opts provider.CallOptions) (*provider.StreamResult, error) {
	m.calls++
	if m.calls != 1 {
		return nil, fmt.Errorf("local approval: unexpected model request %d", m.calls)
	}
	if got := m.ledger(); !slices.Equal(got, m.wantAtCall) {
		return nil, fmt.Errorf("local approval: executions at model call = %+v, want %+v", got, m.wantAtCall)
	}
	m.prompt = opts.Prompt
	encoded, err := json.Marshal(m.prompt)
	if err != nil {
		return nil, err
	}
	var prompt any
	if err := json.Unmarshal(encoded, &prompt); err != nil {
		return nil, err
	}
	if !reflect.DeepEqual(prompt, m.wantPrompt) {
		return nil, fmt.Errorf("local approval: unexpected model prompt %s", encoded)
	}

	stream := make(chan provider.StreamPart, 4)
	reason := provider.FinishReasonToolCalls
	if m.emitCalls {
		stream <- provider.StreamPart{Type: provider.PartToolCall, ToolCallID: "call_read", ToolName: "read_inventory", Input: `{"sku":"read-widget"}`}
		stream <- provider.StreamPart{Type: provider.PartToolCall, ToolCallID: "call_reserve", ToolName: "reserve_inventory", Input: `{"sku":"reserve-widget"}`}
	} else {
		reason = provider.FinishReasonStop
		stream <- provider.StreamPart{Type: provider.PartTextStart, ID: "inventory-text"}
		stream <- provider.StreamPart{Type: provider.PartTextDelta, ID: "inventory-text", Delta: m.reply}
		stream <- provider.StreamPart{Type: provider.PartTextEnd, ID: "inventory-text"}
	}
	stream <- provider.StreamPart{
		Type:         provider.PartFinish,
		FinishReason: &provider.FinishReason{Unified: reason},
		Usage:        &provider.Usage{},
	}
	close(stream)
	return &provider.StreamResult{Stream: stream}, nil
}

func handleLocalApprovalReplay(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Messages   []aisdk.UIMessage    `json:"messages"`
		WantPrompt any                  `json:"wantPrompt"`
		WantAtCall []inventoryExecution `json:"wantAtCall"`
		Reply      string               `json:"reply"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&input); err != nil || len(input.Messages) == 0 {
		http.Error(w, "invalid local approval request", http.StatusBadRequest)
		return
	}

	var mu sync.Mutex
	var executions []inventoryExecution
	makeTool := func(name, output string) (aisdk.Tool, error) {
		return aisdk.TypedTool(aisdk.TypedToolDef[inventoryInput, string]{
			Name: name,
			Execute: func(_ context.Context, input inventoryInput, opts aisdk.ToolExecutionOptions) (string, error) {
				mu.Lock()
				defer mu.Unlock()
				executions = append(executions, inventoryExecution{ToolCallID: opts.ToolCallID, Input: input})
				return output, nil
			},
		})
	}
	read, err := makeTool("read_inventory", "7 available")
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	reserve, err := makeTool("reserve_inventory", "reservation R1")
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	reserve.NeedsApproval = aisdk.ApprovalRequired()
	tools := aisdk.ToolSet{"read_inventory": read, "reserve_inventory": reserve}
	model := &localApprovalReplayModel{
		wantPrompt: input.WantPrompt, wantAtCall: input.WantAtCall, emitCalls: input.Reply == "", reply: input.Reply,
		ledger: func() []inventoryExecution {
			mu.Lock()
			defer mu.Unlock()
			return slices.Clone(executions)
		},
	}
	messages, err := aisdk.ConvertToModelMessages(input.Messages, aisdk.WithTools(tools))
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	agent := aisdk.NewToolLoopAgent(model, aisdk.WithToolLoopAgentOptions(aisdk.WithTools(tools), aisdk.WithStopWhen(aisdk.StepCountIs(3)), aisdk.WithMaxRetries(0)))
	result := agent.Stream(r.Context(), aisdk.WithAgentModelMessages(messages...))
	readerOpts := []aisdk.UIMessageReaderOption{}
	if last := input.Messages[len(input.Messages)-1]; last.Role == aisdk.RoleAssistant {
		readerOpts = append(readerOpts, aisdk.WithUIMessageReaderInitialMessage(last))
	}
	var chunks []aisdk.UIMessageChunk
	checkpointEnd := 0
	for chunk := range result.ToUIMessageStream(aisdk.WithUIMessageStreamOriginalMessages(input.Messages...), aisdk.OnUIMessageStreamError(func(err error) string { return err.Error() })) {
		chunks = append(chunks, chunk)
		if chunk.Type == aisdk.ChunkToolOutputAvailable && chunk.ToolCallID == "call_reserve" {
			checkpointEnd = len(chunks)
		}
	}
	if err := result.Err(); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	assembled, err := aisdk.AssembleUIMessage(approvalReplayChunks(chunks), readerOpts...)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	var checkpoint *aisdk.UIMessage
	if checkpointEnd > 0 {
		message, err := aisdk.AssembleUIMessage(approvalReplayChunks(chunks[:checkpointEnd]), readerOpts...)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		checkpoint = &message
	}
	sse := httptest.NewRecorder()
	if err := aisdk.PipeUIMessageStreamToResponse(sse, approvalReplayChunks(chunks)); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"sse": sse.Body.String(), "ui": assembled, "checkpoint": checkpoint,
		"appHistory": messages, "prompt": model.prompt, "calls": model.calls, "executions": model.ledger(),
		"text": result.Text(), "finish": result.FinishReason().Unified,
	})
}

func approvalReplayChunks(chunks []aisdk.UIMessageChunk) <-chan aisdk.UIMessageChunk {
	stream := make(chan aisdk.UIMessageChunk, len(chunks))
	for _, chunk := range chunks {
		stream <- chunk
	}
	close(stream)
	return stream
}
