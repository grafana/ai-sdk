package anthropic

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"github.com/anthropics/anthropic-sdk-go/v2/option"
	vertexsdk "github.com/anthropics/anthropic-sdk-go/v2/vertex"
	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
)

func TestWebTool_ArgumentContract(t *testing.T) {
	original := vertexGoogleAuth
	t.Cleanup(func() { vertexGoogleAuth = original })
	vertexGoogleAuth = func(ctx context.Context, region, project string, _ ...string) option.RequestOption {
		creds := &google.Credentials{TokenSource: oauth2.StaticTokenSource(&oauth2.Token{AccessToken: "vertex-test-token"})}
		return vertexsdk.WithCredentials(ctx, region, project, creds)
	}

	for _, tc := range []struct {
		name, id, args, want, errorField string
		exactNumbers                     map[string]json.RawMessage
	}{
		{name: `web_search_20250305/["direct"]`, id: "web_search_20250305", args: `{"allowedCallers":["direct"]}`, want: `{"name":"web_search","type":"web_search_20250305","allowed_callers":["direct"]}`},
		{name: `web_search_20250305/[]`, id: "web_search_20250305", args: `{"allowedCallers":[]}`, want: `{"name":"web_search","type":"web_search_20250305","allowed_callers":[]}`},
		{name: `web_search_20250305/["code_execution_20250825","code_execution_20260120"]`, id: "web_search_20250305", args: `{"allowedCallers":["code_execution_20250825","code_execution_20260120"]}`, want: `{"name":"web_search","type":"web_search_20250305","allowed_callers":["code_execution_20250825","code_execution_20260120"]}`},
		{name: `web_search_20250305/["bad"]`, id: "web_search_20250305", args: `{"allowedCallers":["bad"]}`, errorField: "allowedCallers"},
		{name: `web_search_20250305/[1]`, id: "web_search_20250305", args: `{"allowedCallers":[1]}`, errorField: "allowedCallers"},
		{name: `web_search_20250305/"direct"`, id: "web_search_20250305", args: `{"allowedCallers":"direct"}`, errorField: "allowedCallers"},
		{name: `web_search_20250305/null`, id: "web_search_20250305", args: `{"allowedCallers":null}`, errorField: "allowedCallers"},
		{name: `web_search_20250305/[null]`, id: "web_search_20250305", args: `{"allowedCallers":[null]}`, errorField: "allowedCallers"},
		{name: `web_search_20260209/["direct"]`, id: "web_search_20260209", args: `{"allowedCallers":["direct"]}`, want: `{"name":"web_search","type":"web_search_20260209","allowed_callers":["direct"]}`},
		{name: `web_search_20260209/[]`, id: "web_search_20260209", args: `{"allowedCallers":[]}`, want: `{"name":"web_search","type":"web_search_20260209","allowed_callers":[]}`},
		{name: `web_search_20260209/["code_execution_20250825","code_execution_20260120"]`, id: "web_search_20260209", args: `{"allowedCallers":["code_execution_20250825","code_execution_20260120"]}`, want: `{"name":"web_search","type":"web_search_20260209","allowed_callers":["code_execution_20250825","code_execution_20260120"]}`},
		{name: `web_search_20260209/["bad"]`, id: "web_search_20260209", args: `{"allowedCallers":["bad"]}`, errorField: "allowedCallers"},
		{name: `web_search_20260209/[1]`, id: "web_search_20260209", args: `{"allowedCallers":[1]}`, errorField: "allowedCallers"},
		{name: `web_search_20260209/"direct"`, id: "web_search_20260209", args: `{"allowedCallers":"direct"}`, errorField: "allowedCallers"},
		{name: `web_search_20260209/null`, id: "web_search_20260209", args: `{"allowedCallers":null}`, errorField: "allowedCallers"},
		{name: `web_search_20260209/[null]`, id: "web_search_20260209", args: `{"allowedCallers":[null]}`, errorField: "allowedCallers"},
		{name: `web_search_20260318/["direct"]`, id: "web_search_20260318", args: `{"allowedCallers":["direct"]}`, want: `{"name":"web_search","type":"web_search_20260318","allowed_callers":["direct"]}`},
		{name: `web_search_20260318/[]`, id: "web_search_20260318", args: `{"allowedCallers":[]}`, want: `{"name":"web_search","type":"web_search_20260318","allowed_callers":[]}`},
		{name: `web_search_20260318/["code_execution_20250825","code_execution_20260120"]`, id: "web_search_20260318", args: `{"allowedCallers":["code_execution_20250825","code_execution_20260120"]}`, want: `{"name":"web_search","type":"web_search_20260318","allowed_callers":["code_execution_20250825","code_execution_20260120"]}`},
		{name: `web_search_20260318/["bad"]`, id: "web_search_20260318", args: `{"allowedCallers":["bad"]}`, errorField: "allowedCallers"},
		{name: `web_search_20260318/[1]`, id: "web_search_20260318", args: `{"allowedCallers":[1]}`, errorField: "allowedCallers"},
		{name: `web_search_20260318/"direct"`, id: "web_search_20260318", args: `{"allowedCallers":"direct"}`, errorField: "allowedCallers"},
		{name: `web_search_20260318/null`, id: "web_search_20260318", args: `{"allowedCallers":null}`, errorField: "allowedCallers"},
		{name: `web_search_20260318/[null]`, id: "web_search_20260318", args: `{"allowedCallers":[null]}`, errorField: "allowedCallers"},
		{name: `web_fetch_20250910/["direct"]`, id: "web_fetch_20250910", args: `{"allowedCallers":["direct"]}`, want: `{"name":"web_fetch","type":"web_fetch_20250910","allowed_callers":["direct"]}`},
		{name: `web_fetch_20250910/[]`, id: "web_fetch_20250910", args: `{"allowedCallers":[]}`, want: `{"name":"web_fetch","type":"web_fetch_20250910","allowed_callers":[]}`},
		{name: `web_fetch_20250910/["code_execution_20250825","code_execution_20260120"]`, id: "web_fetch_20250910", args: `{"allowedCallers":["code_execution_20250825","code_execution_20260120"]}`, want: `{"name":"web_fetch","type":"web_fetch_20250910","allowed_callers":["code_execution_20250825","code_execution_20260120"]}`},
		{name: `web_fetch_20250910/["bad"]`, id: "web_fetch_20250910", args: `{"allowedCallers":["bad"]}`, errorField: "allowedCallers"},
		{name: `web_fetch_20250910/[1]`, id: "web_fetch_20250910", args: `{"allowedCallers":[1]}`, errorField: "allowedCallers"},
		{name: `web_fetch_20250910/"direct"`, id: "web_fetch_20250910", args: `{"allowedCallers":"direct"}`, errorField: "allowedCallers"},
		{name: `web_fetch_20250910/null`, id: "web_fetch_20250910", args: `{"allowedCallers":null}`, errorField: "allowedCallers"},
		{name: `web_fetch_20250910/[null]`, id: "web_fetch_20250910", args: `{"allowedCallers":[null]}`, errorField: "allowedCallers"},
		{name: `web_fetch_20260209/["direct"]`, id: "web_fetch_20260209", args: `{"allowedCallers":["direct"]}`, want: `{"name":"web_fetch","type":"web_fetch_20260209","allowed_callers":["direct"]}`},
		{name: `web_fetch_20260209/[]`, id: "web_fetch_20260209", args: `{"allowedCallers":[]}`, want: `{"name":"web_fetch","type":"web_fetch_20260209","allowed_callers":[]}`},
		{name: `web_fetch_20260209/["code_execution_20250825","code_execution_20260120"]`, id: "web_fetch_20260209", args: `{"allowedCallers":["code_execution_20250825","code_execution_20260120"]}`, want: `{"name":"web_fetch","type":"web_fetch_20260209","allowed_callers":["code_execution_20250825","code_execution_20260120"]}`},
		{name: `web_fetch_20260209/["bad"]`, id: "web_fetch_20260209", args: `{"allowedCallers":["bad"]}`, errorField: "allowedCallers"},
		{name: `web_fetch_20260209/[1]`, id: "web_fetch_20260209", args: `{"allowedCallers":[1]}`, errorField: "allowedCallers"},
		{name: `web_fetch_20260209/"direct"`, id: "web_fetch_20260209", args: `{"allowedCallers":"direct"}`, errorField: "allowedCallers"},
		{name: `web_fetch_20260209/null`, id: "web_fetch_20260209", args: `{"allowedCallers":null}`, errorField: "allowedCallers"},
		{name: `web_fetch_20260209/[null]`, id: "web_fetch_20260209", args: `{"allowedCallers":[null]}`, errorField: "allowedCallers"},
		{name: `web_fetch_20260318/["direct"]`, id: "web_fetch_20260318", args: `{"allowedCallers":["direct"]}`, want: `{"name":"web_fetch","type":"web_fetch_20260318","allowed_callers":["direct"]}`},
		{name: `web_fetch_20260318/[]`, id: "web_fetch_20260318", args: `{"allowedCallers":[]}`, want: `{"name":"web_fetch","type":"web_fetch_20260318","allowed_callers":[]}`},
		{name: `web_fetch_20260318/["code_execution_20250825","code_execution_20260120"]`, id: "web_fetch_20260318", args: `{"allowedCallers":["code_execution_20250825","code_execution_20260120"]}`, want: `{"name":"web_fetch","type":"web_fetch_20260318","allowed_callers":["code_execution_20250825","code_execution_20260120"]}`},
		{name: `web_fetch_20260318/["bad"]`, id: "web_fetch_20260318", args: `{"allowedCallers":["bad"]}`, errorField: "allowedCallers"},
		{name: `web_fetch_20260318/[1]`, id: "web_fetch_20260318", args: `{"allowedCallers":[1]}`, errorField: "allowedCallers"},
		{name: `web_fetch_20260318/"direct"`, id: "web_fetch_20260318", args: `{"allowedCallers":"direct"}`, errorField: "allowedCallers"},
		{name: `web_fetch_20260318/null`, id: "web_fetch_20260318", args: `{"allowedCallers":null}`, errorField: "allowedCallers"},
		{name: `web_fetch_20260318/[null]`, id: "web_fetch_20260318", args: `{"allowedCallers":[null]}`, errorField: "allowedCallers"},
		{name: "web_search_20260209/omitted", id: "web_search_20260209", want: `{"name":"web_search","type":"web_search_20260209"}`},
		{name: "web_search_20260318/omitted", id: "web_search_20260318", want: `{"name":"web_search","type":"web_search_20260318"}`},
		{name: "web_fetch_20250910/omitted", id: "web_fetch_20250910", want: `{"name":"web_fetch","type":"web_fetch_20250910"}`},
		{name: "web_fetch_20260209/omitted", id: "web_fetch_20260209", want: `{"name":"web_fetch","type":"web_fetch_20260209"}`},
		{name: "web_fetch_20260318/omitted", id: "web_fetch_20260318", want: `{"name":"web_fetch","type":"web_fetch_20260318"}`},
		{name: "omitted", id: "web_search_20250305", want: `{"name":"web_search","type":"web_search_20250305"}`},
		{name: "search zero, empty list and location extensions", id: "web_search_20260318",
			args: `{"maxUses":0,"allowedDomains":[],"userLocation":{"type":"approximate","city":"","extra":42},"extension":false}`,
			want: `{"name":"web_search","type":"web_search_20260318","max_uses":0,"allowed_domains":[],"user_location":{"type":"approximate","city":""}}`},
		{name: "fetch false and citation extension", id: "web_fetch_20260318",
			args:         `{"maxUses":1.50,"maxContentTokens":100000000000000000000.125,"useCache":false,"citations":{"enabled":false,"extra":42}}`,
			want:         `{"name":"web_fetch","type":"web_fetch_20260318","max_uses":1.5,"max_content_tokens":100000000000000000000.125,"use_cache":false,"citations":{"enabled":false}}`,
			exactNumbers: map[string]json.RawMessage{"max_uses": json.RawMessage("1.50"), "max_content_tokens": json.RawMessage("100000000000000000000.125")}},
		{name: "older variants ignore newer fields", id: "web_fetch_20260209", args: `{"useCache":null,"responseInclusion":false}`, want: `{"name":"web_fetch","type":"web_fetch_20260209"}`},
		{name: "null number", id: "web_search_20260209", args: `{"maxUses":null}`, errorField: "maxUses"},
		{name: "wrong number type", id: "web_fetch_20250910", args: `{"maxContentTokens":"1.5"}`, errorField: "maxContentTokens"},
		{name: "null domain entry", id: "web_search_20250305", args: `{"allowedDomains":[null]}`, errorField: "allowedDomains"},
		{name: "missing enabled", id: "web_fetch_20260318", args: `{"citations":{}}`, errorField: "citations.enabled"},
		{name: "invalid location member", id: "web_search_20260318", args: `{"userLocation":{"type":"approximate","city":false}}`, errorField: "userLocation.city"},
		{id: "web_search_20250305", args: `{"maxUses":"two"}`, errorField: "maxUses"},
		{id: "web_search_20260318", args: `{"maxUses":"1.5"}`, errorField: "maxUses"},
		{id: "web_fetch_20260318", args: `{"maxContentTokens":"2.5"}`, errorField: "maxContentTokens"},
		{id: "web_fetch_20260209", args: `{"maxUses":null}`, errorField: "maxUses"},
		{id: "web_search_20260318", args: `{"userLocation":{}}`, errorField: "userLocation.type"},
		{id: "web_search_20250305", args: `{"userLocation":{}}`, errorField: "userLocation.type"},
		{id: "web_fetch_20250910", args: `{"citations":{}}`, errorField: "citations.enabled"},
		{id: "web_search_20260318", args: `{"userLocation":{"type":"precise"}}`, errorField: "userLocation.type"},
		{id: "web_search_20260318", args: `{"userLocation":{"type":"approximate","city":42}}`, errorField: "userLocation.city"},
		{id: "web_search_20260318", args: `{"allowedDomains":["valid.com",4]}`, errorField: "allowedDomains"},
		{id: "web_search_20260318", args: `{"blockedDomains":null}`, errorField: "blockedDomains"},
		{id: "web_search_20260318", args: `{"responseInclusion":"invalid"}`, errorField: "responseInclusion"},
		{id: "web_fetch_20260318", args: `{"citations":{"enabled":"yes"}}`, errorField: "citations.enabled"},
		{id: "web_fetch_20260318", args: `{"useCache":"false"}`, errorField: "useCache"},
		{id: "web_fetch_20260318", args: `{"responseInclusion":null}`, errorField: "responseInclusion"},
	} {
		name := tc.name
		if name == "" {
			name = tc.id + "/" + tc.args
		}
		t.Run(name, func(t *testing.T) {
			var args map[string]json.RawMessage
			if tc.args != "" {
				require.NoError(t, json.Unmarshal([]byte(tc.args), &args))
			}
			maxTokens := 1024
			call := provider.CallOptions{
				MaxOutputTokens: &maxTokens,
				Prompt:          []provider.Message{provider.UserText("hi")},
				Tools:           []provider.Tool{{Type: provider.ToolTypeProvider, ID: "anthropic." + tc.id, Name: "custom_web", Args: args}},
			}
			modelID := "claude-sonnet-4-20250514"
			for _, vertex := range []bool{false, true} {
				if vertex && tc.id != "web_search_20250305" {
					continue
				}
				for _, stream := range []bool{false, true} {
					_, _, warnings, _, err := buildParams(modelID, call, stream)
					assert.Empty(t, warnings, "stream=%t", stream)
					if tc.errorField == "" {
						require.NoError(t, err)
					}
					var body struct{ Tools []json.RawMessage }
					calls := 0
					client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
						calls++
						require.NoError(t, json.NewDecoder(req.Body).Decode(&body))
						return nil, errors.New("test transport captured request")
					})}
					var model provider.LanguageModel
					requestOptions := WithRequestOptions(option.WithHTTPClient(client), option.WithMaxRetries(0))
					if vertex {
						model, err = NewVertex(t.Context(), "us-east5", "project", modelID, requestOptions)
						require.NoError(t, err)
					} else {
						model = New("test-key", modelID, requestOptions)
					}
					if stream {
						_, err = model.DoStream(t.Context(), call)
					} else {
						_, err = model.DoGenerate(t.Context(), call)
					}
					if tc.errorField != "" {
						assert.ErrorContains(t, err, "invalid anthropic."+tc.id+" tool arguments")
						assert.ErrorContains(t, err, tc.errorField)
						assert.Zero(t, calls)
					} else {
						assert.ErrorContains(t, err, "test transport captured request")
						require.Equal(t, 1, calls)
						require.Len(t, body.Tools, 1)
						assert.JSONEq(t, tc.want, string(body.Tools[0]))
						var native map[string]json.RawMessage
						require.NoError(t, json.Unmarshal(body.Tools[0], &native))
						for key, expected := range tc.exactNumbers {
							assert.Equal(t, expected, native[key], key)
						}
					}
				}
			}
		})
	}
}
