package aisdk

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUIMessage_WirePartPresence(t *testing.T) {
	approved := false
	wantParts := []string{
		`{"type":"text","text":""}`,
		`{"type":"tool-example","toolCallId":"c","toolName":"example","state":"approval-responded","approval":{"id":"a","approved":false}}`,
		`{"type":"file","mediaType":"application/pdf","url":"","providerReference":{}}`,
		`{"type":"file","mediaType":"application/pdf","url":""}`,
		`{"type":"data-example","id":"d","data":null}`,
		`{"type":"step-start"}`,
	}
	got, err := json.Marshal(UIMessage{Parts: []Part{
		TextPart{},
		ToolInvocationPart{ToolCallID: "c", ToolName: "example", State: ToolStateApprovalResponded, Approval: &ToolApproval{ID: "a", Approved: &approved}},
		FilePart{MediaType: "application/pdf", ProviderReference: map[string]string{}},
		FilePart{MediaType: "application/pdf"},
		DataPart{DataName: "example", ID: "d"},
		StepStartPart{},
	}})
	require.NoError(t, err)
	var wire struct {
		Parts []json.RawMessage `json:"parts"`
	}
	require.NoError(t, json.Unmarshal(got, &wire))
	require.Len(t, wire.Parts, len(wantParts))
	for i, want := range wantParts {
		assert.JSONEq(t, want, string(wire.Parts[i]), "part %d", i)
	}
}
