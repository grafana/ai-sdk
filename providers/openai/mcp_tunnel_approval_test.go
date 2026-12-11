package openai

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestResponses_MCPApprovalPolicy(t *testing.T) {
	const fakeCredential = "fake-mcp-approval-credential"
	for _, tc := range []struct {
		name, approval, wire, errorPath string
		legacy                          bool
	}{
		{name: "omitted", wire: `"never"`},
		{name: "always", approval: `"always"`, wire: `"always"`},
		{name: "never", approval: `"never"`, wire: `"never"`},
		{name: "empty object", approval: `{}`, wire: `"never"`},
		{name: "unknown outer fields stripped", approval: `{"always":{"readOnly":false}}`, wire: `"never"`},
		{name: "empty filter", approval: `{"never":{}}`, wire: `{"never":{}}`},
		{name: "unknown filter fields stripped", approval: `{"never":{"readOnly":true}}`, wire: `{"never":{}}`},
		{name: "empty names", approval: `{"never":{"toolNames":[]}}`, wire: `{"never":{"tool_names":[]}}`},
		{name: "names and additive filter field", approval: `{"never":{"toolNames":["lookup",""],"readOnly":true}}`, wire: `{"never":{"tool_names":["lookup",""]}}`},
		{name: "null", approval: `null`, errorPath: "requireApproval"},
		{name: "unsupported enum", approval: `"` + fakeCredential + `"`, errorPath: "requireApproval"},
		{name: "wrong top-level type", approval: `false`, errorPath: "requireApproval"},
		{name: "array not object", approval: `[]`, errorPath: "requireApproval"},
		{name: "null filter", approval: `{"never":null}`, errorPath: "requireApproval.never"},
		{name: "wrong filter type", approval: `{"never":"` + fakeCredential + `"}`, errorPath: "requireApproval.never"},
		{name: "null tool names", approval: `{"never":{"toolNames":null}}`, errorPath: "requireApproval.never.toolNames"},
		{name: "wrong tool names type", approval: `{"never":{"toolNames":{}}}`, errorPath: "requireApproval.never.toolNames"},
		{name: "null name", approval: `{"never":{"toolNames":[null]}}`, errorPath: "requireApproval.never.toolNames"},
		{name: "wrong name type", approval: `{"never":{"toolNames":[false]}}`, errorPath: "requireApproval.never.toolNames"},
		{name: "legacy wrong type still defaults", legacy: true, approval: `false`, wire: `"never"`},
		{name: "legacy expanded approval filter retained", legacy: true, approval: `{"always":{"readOnly":false,"toolNames":["lookup"]}}`, wire: `{"always":{"read_only":false,"tool_names":["lookup"]}}`},
	} {
		for _, mode := range []string{"generate", "stream"} {
			t.Run(tc.name+"/"+mode, func(t *testing.T) {
				target := `"tunnelId":"tunnel_fake"`
				if tc.legacy {
					target = `"serverUrl":"https://mcp.example.test"`
				}
				tool := hostedTool(t, toolIDMCP, `{"serverLabel":"lookup","authorization":"`+fakeCredential+`",`+target+`}`)
				if tc.approval != "" {
					tool.Args["requireApproval"] = json.RawMessage(tc.approval)
				}
				var calls int
				model := hostedToolModel(func(req *http.Request) (*http.Response, error) {
					calls++
					if tc.errorPath == "" {
						var body struct {
							Tools []struct {
								RequireApproval json.RawMessage `json:"require_approval"`
							} `json:"tools"`
						}
						require.NoError(t, json.NewDecoder(req.Body).Decode(&body))
						require.Len(t, body.Tools, 1)
						assert.JSONEq(t, tc.wire, string(body.Tools[0].RequireApproval))
					}
					return hostedToolHTTPResponse(req, mode, hostedToolResponse), nil
				})
				_, _, err := callHostedTool(t, model, provider.CallOptions{Tools: []provider.Tool{tool}}, mode)
				if tc.errorPath == "" {
					require.NoError(t, err)
					assert.Equal(t, 1, calls)
					return
				}
				require.Error(t, err)
				assert.False(t, strings.Contains(err.Error(), fakeCredential), "validation exposed a credential")
				assert.True(t, strings.Contains(err.Error(), "mcp."+tc.errorPath), "validation error must identify the field")
				assert.Zero(t, calls)
			})
		}
	}
}
