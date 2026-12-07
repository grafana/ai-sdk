package aisdk

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestToolApproval_RequestReason(t *testing.T) {
	for _, reason := range []string{"over budget", "", " "} {
		for _, mode := range []string{"stream", "generate"} {
			t.Run(mode+"/"+reason, func(t *testing.T) {
				model := &mockModel{streamFunc: func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
					return &provider.StreamResult{Stream: toolCallStreamParts("transfer", `{}`)}, nil
				}}
				executions := 0
				tools := ToolSet{"transfer": {Execute: func(context.Context, json.RawMessage, ToolExecutionOptions) (json.RawMessage, error) {
					executions++
					return json.RawMessage(`{}`), nil
				}}}
				policy := ToolApprovalMap{"transfer": ApprovalPolicy(ToolApprovalUserApproval, reason)}
				var steps []StepResult
				var content []ContentPart
				var messages []provider.Message
				if mode == "stream" {
					result := StreamText(t.Context(), model, WithTools(tools), WithToolApproval(policy))
					var requests []StreamToolApprovalRequest
					for part := range result.FullStream() {
						if request, ok := part.(StreamToolApprovalRequest); ok {
							requests = append(requests, request)
							chunks := translateToChunks(request, uiMessageStreamConfig{})
							require.Len(t, chunks, 1)
							assertApprovalReasonJSON(t, chunks[0], reason)
						}
					}
					require.NoError(t, result.Err())
					require.Len(t, requests, 1)
					assert.Equal(t, reason, requests[0].Reason)
					steps, content, messages = result.Steps(), result.Content(), result.ResponseMessages()
				} else {
					result, err := GenerateText(t.Context(), model, WithTools(tools), WithToolApproval(policy))
					require.NoError(t, err)
					steps, content, messages = result.Steps, result.Content, result.ResponseMessages
				}
				assert.Zero(t, executions)
				require.Len(t, steps, 1)
				require.Len(t, steps[0].ToolApprovalRequests, 1)
				assert.Equal(t, reason, steps[0].ToolApprovalRequests[0].Reason)
				assertApprovalReasonJSON(t, steps[0].ToolApprovalRequests[0], reason)
				require.Len(t, content, 2)
				request, ok := content[1].(ToolApprovalRequestContent)
				require.True(t, ok)
				assert.Equal(t, reason, request.Reason)
				for _, response := range [][]provider.Message{messages, steps[0].Response.Messages} {
					require.Len(t, response, 1)
					require.Len(t, response[0].Content, 2)
					assert.Equal(t, provider.ContentPartTypeToolApprovalRequest, response[0].Content[1].Type)
					assert.Equal(t, reason, response[0].Content[1].Reason)
					assertApprovalReasonJSON(t, response[0].Content[1], reason)
				}
			})
		}
	}
}

func TestToolApproval_RequestReasonResponseProjection(t *testing.T) {
	request := ToolApprovalRequest{ApprovalID: "approval-1", ToolCallID: "call-1", ToolName: "transfer", Reason: "over budget"}
	for _, recorded := range []bool{false, true} {
		t.Run(map[bool]string{false: "grouped", true: "recorded"}[recorded], func(t *testing.T) {
			step := StepResult{ToolCalls: []ToolCall{{ToolCallID: "call-1", ToolName: "transfer", Input: json.RawMessage(`{}`)}}, ToolApprovalRequests: []ToolApprovalRequest{request}}
			if recorded {
				step.responseContent = []provider.ContentPart{provider.ToolCallPart("call-1", "transfer", json.RawMessage(`{}`))}
			}
			parts := buildResponseContent(step, nil)
			require.Len(t, parts, 2)
			assert.Equal(t, request.Reason, parts[1].Reason)
			messages := ToResponseMessages(parts)
			require.Len(t, messages, 1)
			assert.Equal(t, request.Reason, messages[0].Content[1].Reason)
		})
	}
}

func TestToolApproval_RequestReasonSignature(t *testing.T) {
	var signature string
	for _, reason := range []string{"", "over budget", "requires operator review"} {
		request := ToolApprovalRequest{ApprovalID: "approval-1", ToolCallID: "call-1", ToolName: "transfer", Input: json.RawMessage(`{}`), Reason: reason}
		require.NoError(t, maybeSignToolApproval([]byte("secret"), &request))
		require.NotEmpty(t, request.Signature)
		if signature == "" {
			signature = request.Signature
		}
		assert.Equal(t, signature, request.Signature)
		valid, err := verifyToolApprovalSignature([]byte("secret"), request.Signature, request.ApprovalID, request.ToolCallID, request.ToolName, request.Input)
		require.NoError(t, err)
		assert.True(t, valid)
	}
}

func TestToolApproval_AutomaticReasonStaysOnResponse(t *testing.T) {
	for _, status := range []ToolApprovalStatus{ToolApprovalApproved, ToolApprovalDenied} {
		t.Run(string(status), func(t *testing.T) {
			model := &mockModel{streamFunc: func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
				return &provider.StreamResult{Stream: toolCallStreamParts("transfer", `{}`)}, nil
			}}
			result := StreamText(t.Context(), model, WithTools(ToolSet{"transfer": {}}), WithToolApproval(ToolApprovalMap{"transfer": ApprovalPolicy(status, "policy reason")}))
			var requests, responses int
			for part := range result.FullStream() {
				switch p := part.(type) {
				case StreamToolApprovalRequest:
					requests++
					assert.Empty(t, p.Reason)
					assertApprovalReasonJSON(t, translateToChunks(p, uiMessageStreamConfig{})[0], "")
				case StreamToolApprovalResponse:
					responses++
					assert.Equal(t, "policy reason", p.Reason)
				}
			}
			require.NoError(t, result.Err())
			assert.Equal(t, 1, requests)
			assert.Equal(t, 1, responses)
		})
	}
}

func assertApprovalReasonJSON(t *testing.T, value any, reason string) {
	t.Helper()
	data, err := json.Marshal(value)
	require.NoError(t, err)
	var object map[string]any
	require.NoError(t, json.Unmarshal(data, &object))
	if reason == "" {
		assert.NotContains(t, object, "reason")
	} else {
		assert.Equal(t, reason, object["reason"])
	}
}
