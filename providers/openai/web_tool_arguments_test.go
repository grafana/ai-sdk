package openai

import (
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"github.com/grafana/ai-sdk/provider"
	"github.com/openai/openai-go/v4/option"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWebTool_ArgumentContract(t *testing.T) {
	for _, tc := range []struct {
		name, id, args, want, errorField string
	}{
		{name: "omitted", id: toolIDWebSearch, want: `{"type":"web_search"}`},
		{name: "empty filters", id: toolIDWebSearch, args: `{"filters":{}}`, want: `{"type":"web_search","filters":{}}`},
		{name: "false empty lists and extension fields", id: toolIDWebSearch,
			args: `{"filters":{"allowedDomains":[],"blockedDomains":["example.com"],"extra":null},"externalWebAccess":false,"userLocation":{"type":"approximate","city":"","extension":true},"extension":0}`,
			want: `{"type":"web_search","filters":{"allowed_domains":[],"blocked_domains":["example.com"]},"external_web_access":false,"user_location":{"type":"approximate","city":""}}`},
		{name: "unknown filter member only", id: toolIDWebSearch, args: `{"filters":{"AllowedDomains":null}}`, want: `{"type":"web_search","filters":{}}`},
		{name: "null filters", id: toolIDWebSearch, args: `{"filters":null}`, errorField: "filters"},
		{name: "wrong filter type", id: toolIDWebSearch, args: `{"filters":[]}`, errorField: "filters"},
		{name: "null domain list", id: toolIDWebSearch, args: `{"filters":{"allowedDomains":null}}`, errorField: "filters.allowedDomains"},
		{name: "null domain array element", id: toolIDWebSearch, args: `{"filters":{"blockedDomains":[null]}}`, errorField: "filters.blockedDomains"},
		{name: "wrong domain array element", id: toolIDWebSearch, args: `{"filters":{"blockedDomains":[0]}}`, errorField: "filters.blockedDomains"},
		{name: "null external access", id: toolIDWebSearch, args: `{"externalWebAccess":null}`, errorField: "externalWebAccess"},
		{name: "wrong external access type", id: toolIDWebSearch, args: `{"externalWebAccess":"false"}`, errorField: "externalWebAccess"},
		{name: "zero is not a search context size", id: toolIDWebSearch, args: `{"searchContextSize":0}`, errorField: "searchContextSize"},
		{name: "unknown context size", id: toolIDWebSearch, args: `{"searchContextSize":"extra"}`, errorField: "searchContextSize"},
		{name: "null location", id: toolIDWebSearch, args: `{"userLocation":null}`, errorField: "userLocation"},
		{name: "missing location type", id: toolIDWebSearch, args: `{"userLocation":{}}`, errorField: "userLocation.type"},
		{name: "wrong location city type", id: toolIDWebSearch, args: `{"userLocation":{"type":"approximate","city":false}}`, errorField: "userLocation.city"},
		{name: "preview ignores search-only options", id: toolIDWebSearchPreview,
			args: `{"searchContextSize":"low","filters":null,"externalWebAccess":0}`, want: `{"type":"web_search_preview","search_context_size":"low"}`},
		{name: "preview rejects null context size", id: toolIDWebSearchPreview, args: `{"searchContextSize":null}`, errorField: "searchContextSize"},
		{name: "preview rejects wrong location enum", id: toolIDWebSearchPreview, args: `{"userLocation":{"type":"other"}}`, errorField: "userLocation.type"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var args map[string]json.RawMessage
			if tc.args != "" {
				require.NoError(t, json.Unmarshal([]byte(tc.args), &args))
			}
			call := provider.CallOptions{
				Prompt: []provider.Message{provider.UserText("hi")},
				Tools:  []provider.Tool{{Type: provider.ToolTypeProvider, ID: tc.id, Name: "custom_web", Args: args}},
			}
			_, warnings, _, err := buildParams("gpt-4o", call)
			require.Empty(t, warnings)
			if tc.errorField == "" {
				require.NoError(t, err)
			}
			for _, stream := range []bool{false, true} {
				var body struct{ Tools []json.RawMessage }
				calls := 0
				client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
					calls++
					require.NoError(t, json.NewDecoder(req.Body).Decode(&body))
					return nil, errors.New("test transport captured request")
				})}
				model := NewResponses("test-key", "gpt-4o", WithRequestOptions(option.WithHTTPClient(client), option.WithMaxRetries(0)))
				if stream {
					_, err = model.DoStream(t.Context(), call)
				} else {
					_, err = model.DoGenerate(t.Context(), call)
				}
				if tc.errorField != "" {
					assert.ErrorContains(t, err, tc.errorField, "stream=%t", stream)
					assert.ErrorContains(t, err, tc.id, "stream=%t", stream)
					assert.Zero(t, calls, "stream=%t", stream)
				} else {
					assert.ErrorContains(t, err, "test transport captured request")
					require.Equal(t, 1, calls)
					require.Len(t, body.Tools, 1)
					assert.JSONEq(t, tc.want, string(body.Tools[0]))
				}
			}
		})
	}
}
