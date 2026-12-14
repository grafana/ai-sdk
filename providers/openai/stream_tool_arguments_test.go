package openai

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/grafana/ai-sdk/provider"
	"github.com/openai/openai-go/v3/responses"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStream_CodeInterpreterItemDoneWithoutInputStart(t *testing.T) {
	parts := collectParts(t,
		`{"type":"response.output_item.done","output_index":0,"item":{"type":"code_interpreter_call","id":"ci","status":"completed","container_id":"ctr","code":"print(1)","outputs":[]}}`,
	)
	require.Equal(t, []provider.StreamPartType{provider.PartStreamStart, provider.PartToolCall, provider.PartToolResult, provider.PartFinish}, partTypes(parts))
	assert.JSONEq(t, `{"containerId":"ctr","code":"print(1)"}`, parts[1].Input)
}

func TestStream_ToolArgumentSplits(t *testing.T) {
	const id = "id\"\\\n☃"
	const path = "src/\"a\\b\".txt"
	const payload = "line(\"☃\")\n<>&\\\t\x01"
	for _, tc := range []struct {
		name, itemType, eventType, field string
		providerExecuted                 bool
	}{
		{"interpreter", "code_interpreter_call", "response.code_interpreter_call_code", "code", true},
		{"patch", "apply_patch_call", "response.apply_patch_call_operation_diff", "diff", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, mode := range []string{"split", "field done only", "item done only", "contradictory done"} {
				run := func(t *testing.T, fragments []string, fieldDone bool, wantPayload string) {
					t.Helper()
					a := newStreamAdapter(nil, buildResult{}, responses.ResponseNewParams{}, nil, seqIDGen(), "openai")
					ch := make(chan provider.StreamPart, 24)
					send := func(eventType string, fields map[string]any) {
						t.Helper()
						fields["type"] = eventType
						fields["output_index"] = 0
						fields["item_id"] = id
						raw, err := json.Marshal(fields)
						require.NoError(t, err)
						a.handleEvent(unmarshalEvent(t, string(raw)), ch)
					}
					arguments := func(data string) map[string]any {
						if tc.providerExecuted {
							return map[string]any{"containerId": id, "code": data}
						}
						return map[string]any{"callId": id, "operation": map[string]any{"type": "update_file", "path": path, "diff": data}}
					}
					item := func(status, data string) map[string]any {
						fields := map[string]any{"type": tc.itemType, "id": id, "status": status}
						if tc.providerExecuted {
							fields["container_id"] = id
							fields["code"] = data
							fields["outputs"] = []any{}
						} else {
							fields["call_id"] = id
							fields["operation"] = arguments(data)["operation"]
						}
						return map[string]any{"item": fields}
					}
					send("response.output_item.added", item("in_progress", ""))
					for _, fragment := range fragments {
						before := len(ch)
						send(tc.eventType+".delta", map[string]any{"delta": fragment})
						if fragment != "" {
							assert.Greater(t, len(ch), before, "must emit each nonempty field fragment before completion")
						}
					}
					finalContainer := id
					completed := item("completed", payload)
					if tc.providerExecuted {
						completedItem := completed["item"].(map[string]any)
						completedItem["container_id"] = "item_done_container"
						if fieldDone {
							completedItem["code"] = "different item-done code"
						} else {
							finalContainer = "item_done_container"
						}
					}
					if fieldDone {
						fieldValue := payload
						if !tc.providerExecuted && wantPayload != payload {
							fieldValue = "different field-done diff"
						}
						send(tc.eventType+".done", map[string]any{tc.field: fieldValue})
					}
					beforeItemDone := len(ch)
					send("response.output_item.done", completed)
					close(ch)

					var deltas strings.Builder
					stage := provider.PartToolInputStart
					var call provider.StreamPart
					partIndex := -1
					for p := range ch {
						partIndex++
						switch p.Type {
						case provider.PartStreamStart:
							assert.Equal(t, provider.PartToolInputStart, stage)
						case provider.PartToolInputStart:
							require.Equal(t, stage, p.Type)
							assert.Equal(t, id, p.ID)
							assert.Equal(t, tc.providerExecuted, p.ProviderExecuted)
							stage = provider.PartToolInputDelta
						case provider.PartToolInputDelta:
							require.Equal(t, stage, p.Type)
							assert.Equal(t, id, p.ID)
							deltas.WriteString(p.Delta)
						case provider.PartToolInputEnd:
							require.Equal(t, provider.PartToolInputDelta, stage)
							assert.Equal(t, id, p.ID)
							stage = provider.PartToolCall
						case provider.PartToolCall:
							require.Equal(t, stage, p.Type)
							assert.Equal(t, id, p.ToolCallID)
							assert.Equal(t, tc.providerExecuted, p.ProviderExecuted)
							call = p
							assert.Equal(t, tc.providerExecuted && fieldDone, partIndex < beforeItemDone)
							stage = provider.PartToolResult
						case provider.PartToolResult:
							require.Equal(t, stage, p.Type)
							assert.True(t, tc.providerExecuted)
							assert.Equal(t, id, p.ToolCallID)
							stage = ""
						default:
							t.Fatalf("unexpected part: %v", p.Type)
						}
					}
					require.Equal(t, provider.PartToolCall, call.Type)
					if tc.providerExecuted {
						assert.Empty(t, stage, "expected provider result after the call")
					} else {
						assert.Equal(t, provider.PartToolResult, stage, "client tool has no provider result")
					}
					var finalArgs, previewArgs map[string]any
					require.NoError(t, json.Unmarshal([]byte(call.Input), &finalArgs))
					require.NoError(t, json.Unmarshal([]byte(deltas.String()), &previewArgs))
					wantFinal, wantPreview := arguments(payload), arguments(wantPayload)
					if tc.providerExecuted {
						wantFinal["containerId"] = finalContainer
					}
					assert.Equal(t, wantFinal, finalArgs)
					assert.Equal(t, wantPreview, previewArgs)
					if wantPayload == payload && id == finalContainer {
						assert.Equal(t, finalArgs, previewArgs)
					}
				}
				t.Run(mode, func(t *testing.T) {
					switch mode {
					case "split":
						for split := range len(payload) + 1 {
							if split < len(payload) && payload[split]&0xc0 == 0x80 {
								continue
							}
							t.Run(fmt.Sprintf("byte_%d", split), func(t *testing.T) {
								run(t, []string{payload[:split], payload[split:]}, true, payload)
							})
						}
					case "field done only":
						run(t, []string{""}, true, payload)
					case "item done only":
						run(t, nil, false, payload)
					case "contradictory done":
						run(t, []string{"different"}, true, "different")
					}
				})
			}
		})
	}
}
