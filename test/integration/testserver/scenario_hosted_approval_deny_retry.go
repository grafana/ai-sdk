package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"
	"sync/atomic"

	aisdk "github.com/grafana/ai-sdk"
	"github.com/grafana/ai-sdk/provider"
	"github.com/grafana/ai-sdk/providers/openai"
	"github.com/grafana/ai-sdk/schema"
	"github.com/openai/openai-go/v4/option"
)

//go:embed fixtures/responses-synthetic-hosted-deny-retry.json
var hostedDenyRetryFixture []byte

func init() { registerScenario("hosted-approval-deny-retry", handleHostedDenyRetry) }

type hostedDenyRetryStage struct {
	Input    []map[string]any  `json:"input"`
	Response []json.RawMessage `json:"response"`
}

type hostedDenyRetryTransport struct {
	stages   []hostedDenyRetryStage
	requests []hostedApprovalRequest
	released int
}

func (p *hostedDenyRetryTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	stage := p.released
	if r.Method != http.MethodPost || r.URL.String() != hostedApprovalBaseURL+"/responses" || stage >= len(p.stages) {
		return nil, fmt.Errorf("hosted denial replay: unexpected request at stage %d: %s %s", stage+1, r.Method, r.URL)
	}
	var body struct {
		hostedApprovalRequest
		Stream             bool            `json:"stream"`
		Store              bool            `json:"store"`
		PreviousResponseID json.RawMessage `json:"previous_response_id"`
		Conversation       json.RawMessage `json:"conversation"`
	}
	decodeErr := json.NewDecoder(r.Body).Decode(&body)
	if err := errors.Join(decodeErr, r.Body.Close()); err != nil {
		return nil, fmt.Errorf("hosted denial replay: reading request: %w", err)
	}
	p.requests = append(p.requests, body.hostedApprovalRequest)
	if !body.Stream || !body.Store || body.PreviousResponseID != nil || body.Conversation != nil {
		return nil, errors.New("hosted denial replay: expected stored-item streaming without previous_response_id or conversation")
	}
	if want := p.stages[stage].Input; !reflect.DeepEqual(body.Input, want) {
		return nil, fmt.Errorf("hosted denial replay: stage %d rejected native input %v, want %v", stage+1, body.Input, want)
	}
	var sse strings.Builder
	for _, event := range p.stages[stage].Response {
		fmt.Fprintf(&sse, "data: %s\n\n", event)
	}
	p.released++
	return &http.Response{
		StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}},
		Body: io.NopCloser(strings.NewReader(sse.String())), Request: r,
	}, nil
}

type hostedDenyRetryRun struct {
	Chunks []aisdk.UIMessageChunk `json:"chunks"`
	result *aisdk.StreamTextResult
}

func handleHostedDenyRetry(w http.ResponseWriter, r *http.Request) {
	transcript, err := runHostedDenyRetry(r.Context())
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(transcript)
}

func runHostedDenyRetry(ctx context.Context) (map[string]any, error) {
	var replay hostedDenyRetryTransport
	if err := json.Unmarshal(hostedDenyRetryFixture, &replay.stages); err != nil {
		return nil, fmt.Errorf("reading hosted denial replay fixture: %w", err)
	}
	model := openai.NewResponses("offline-test-key", "gpt-5-mini", openai.WithRequestOptions(
		option.WithBaseURL(hostedApprovalBaseURL), option.WithHTTPClient(&http.Client{Transport: &replay}), option.WithMaxRetries(0),
	))
	inputSchema, err := schema.SchemaFromJSON(json.RawMessage(`{"type":"object","properties":{"slot":{"type":"string"}},"required":["slot"]}`))
	if err != nil {
		return nil, err
	}
	var localExecutions, hostedExecutions atomic.Int32
	tools := aisdk.ToolSet{
		"MCP": {
			Type: aisdk.UserToolProvider, ID: "openai.mcp",
			Args: map[string]json.RawMessage{
				"serverLabel": json.RawMessage(`"calendar"`), "serverUrl": json.RawMessage(`"https://mcp.invalid"`), "requireApproval": json.RawMessage(`"always"`),
			},
		},
		"reserve": {
			InputSchema: inputSchema,
			Execute: func(_ context.Context, input json.RawMessage, opts aisdk.ToolExecutionOptions) (json.RawMessage, error) {
				localExecutions.Add(1)
				if string(input) != `{"slot":"one"}` || opts.ToolCallID != "call_local" {
					return nil, fmt.Errorf("unexpected local execution: %s %s", opts.ToolCallID, input)
				}
				return json.RawMessage(`{"reserved":"one"}`), nil
			},
		},
		"mcp.confirm_slot": {
			Type: aisdk.UserToolDynamic, InputSchema: inputSchema,
			Execute: func(context.Context, json.RawMessage, aisdk.ToolExecutionOptions) (json.RawMessage, error) {
				hostedExecutions.Add(1)
				return nil, errors.New("hosted tool must not execute locally")
			},
		},
	}
	store := true
	run := func(history []provider.Message) hostedDenyRetryRun {
		result := aisdk.StreamText(ctx, model, aisdk.WithModelMessages(history...), aisdk.WithTools(tools),
			aisdk.WithActiveTools("MCP", "reserve"), aisdk.WithMaxRetries(0), aisdk.WithStopWhen(aisdk.StepCountIs(1)),
			aisdk.WithProviderOptions(openai.OpenAIResponsesOptions{Store: &store}))
		attempt := hostedDenyRetryRun{result: result, Chunks: []aisdk.UIMessageChunk{}}
		for chunk := range result.ToUIMessageStream(aisdk.WithUIMessageStreamGenerateID(func() string { return "mixed" })) {
			attempt.Chunks = append(attempt.Chunks, chunk)
		}
		return attempt
	}
	decision := func(history []provider.Message, id string, approve bool) []provider.Message {
		return append(append([]provider.Message{}, history...), provider.NewToolMessage(provider.ProviderExecutedToolApprovalResponsePart(id, approve, "")))
	}

	history := []provider.Message{provider.UserText("Reserve and confirm slot one.")}
	first := run(history)
	approvalA, err := hostedDenyRetryPending(first.result)
	if err != nil {
		return nil, fmt.Errorf("mixed local and hosted approval: %w", err)
	}
	history = decision(append(history, first.result.ResponseMessages()...), approvalA.ApprovalID, false)
	second := run(history)
	approvalB, err := hostedDenyRetryPending(second.result)
	if err != nil {
		return nil, fmt.Errorf("deny A before retry B: %w", err)
	}
	history = append(history, second.result.ResponseMessages()...)

	wrong := run(decision(history, approvalB.ToolCallID, true))
	var invalid *aisdk.InvalidToolApprovalError
	if err := wrong.result.Err(); !errors.As(err, &invalid) || invalid.ApprovalID != approvalB.ToolCallID || len(replay.requests) != 2 || replay.released != 2 {
		return nil, fmt.Errorf("dummy call ID must fail approval validation before native dispatch: %v", err)
	}
	stale := run(decision(history, approvalA.ApprovalID, true))
	if err := stale.result.Err(); err == nil || len(replay.requests) != 3 || replay.released != 2 {
		return nil, fmt.Errorf("stale approval A must reach but not pass the final native input gate: %v", err)
	}
	if localExecutions.Load() != 1 || hostedExecutions.Load() != 0 {
		return nil, fmt.Errorf("rejected decisions changed execution counts: local=%d hosted=%d", localExecutions.Load(), hostedExecutions.Load())
	}
	third := run(decision(history, approvalB.ApprovalID, true))
	if err := third.result.Err(); err != nil {
		return nil, fmt.Errorf("approve B (hosted executions=%d): %w", hostedExecutions.Load(), err)
	}
	if len(third.result.Steps()) != 1 {
		return nil, errors.New("expected one final model step")
	}

	resultIDs := func(result *aisdk.StreamTextResult) []string {
		ids := []string{}
		for _, output := range result.ToolResults() {
			ids = append(ids, output.ToolCallID)
		}
		return ids
	}
	return map[string]any{
		"requests": replay.requests, "released": replay.released, "localExecutions": localExecutions.Load(), "hostedExecutions": hostedExecutions.Load(),
		"approvals": [][2]string{{approvalA.ApprovalID, approvalA.ToolCallID}, {approvalB.ApprovalID, approvalB.ToolCallID}},
		"stages":    []hostedDenyRetryRun{first, second, third}, "rejected": []hostedDenyRetryRun{wrong, stale},
		"resultIds": [][]string{resultIDs(first.result), resultIDs(second.result), resultIDs(third.result), resultIDs(wrong.result), resultIDs(stale.result)},
		"finish":    third.result.FinishReason().Unified, "text": third.result.Text(),
	}, nil
}

func hostedDenyRetryPending(result *aisdk.StreamTextResult) (aisdk.ToolApprovalRequest, error) {
	if err := result.Err(); err != nil {
		return aisdk.ToolApprovalRequest{}, err
	}
	steps := result.Steps()
	if len(steps) != 1 || len(steps[0].ToolApprovalRequests) != 1 {
		return aisdk.ToolApprovalRequest{}, errors.New("expected one model step with one pending hosted approval")
	}
	return steps[0].ToolApprovalRequests[0], nil
}
