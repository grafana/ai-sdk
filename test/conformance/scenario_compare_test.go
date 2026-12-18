//go:build conformance

package conformance

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCompareScenario_Artifacts(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*ScenarioResult, []RequestSnapshot)
		want   string
		object *string
	}{
		{"matching", func(*ScenarioResult, []RequestSnapshot) {}, "", nil},
		{"chunks", func(r *ScenarioResult, _ []RequestSnapshot) { r.Chunks = nil }, "chunk count", nil},
		{"request", func(_ *ScenarioResult, requests []RequestSnapshot) { requests[0].Path = "/wrong" }, "path mismatch", nil},
		{"object", func(r *ScenarioResult, _ []RequestSnapshot) { r.Object = nil }, "expected-object.json", nil},
		{"usage", func(r *ScenarioResult, _ []RequestSnapshot) { r.Usage = nil }, "expected-usage.json", nil},
		{"error", func(r *ScenarioResult, _ []RequestSnapshot) { r.Error = "rejected" }, "unexpected execution error", nil},
		{"provider parts", func(r *ScenarioResult, _ []RequestSnapshot) { r.ProviderParts[0][0]["type"] = "text-start" }, "provider parts differ", nil},
		{"missing provider parts", func(r *ScenarioResult, _ []RequestSnapshot) { r.ProviderParts = nil }, "model call count", nil},
		{"asserted object golden missing", func(*ScenarioResult, []RequestSnapshot) {}, "reading expected-object.json", new("")},
		{"asserted object golden null", func(*ScenarioResult, []RequestSnapshot) {}, "non-null expected-object.json", new("null")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			for file, body := range map[string]string{
				"config.yaml":             "model: test\nassertOutputValue: true\n",
				"expected.jsonl":          "{\"type\":\"start\"}\n",
				"expected-requests.jsonl": "{\"method\":\"POST\",\"path\":\"/v1\",\"headers\":{},\"body\":{\"count\":1}}\n",
				"expected-object.json":    "{\"value\":true}",
				"expected-usage.json":     "[]",
				providerPartsFile:         "{\"parts\":[{\"type\":\"stream-start\"}]}\n",
			} {
				require.NoError(t, os.WriteFile(filepath.Join(dir, file), []byte(body), 0o600))
			}
			if tc.object != nil {
				path := filepath.Join(dir, "expected-object.json")
				if *tc.object == "" {
					require.NoError(t, os.Remove(path))
				} else {
					require.NoError(t, os.WriteFile(path, []byte(*tc.object), 0o600))
				}
			}
			result := ScenarioResult{Chunks: []map[string]any{{"type": "start"}}, Object: map[string]any{"value": true}, Usage: []provider.Usage{}, ProviderParts: []providerPartsCall{{{"type": "stream-start"}}}}
			requests := []RequestSnapshot{{Method: "POST", Path: "/v1", Headers: map[string]string{}, Body: map[string]any{"count": float64(1)}}}
			tc.mutate(&result, requests)
			errors, err := CompareScenario(TestCase{Dir: dir}, result, requests, false, nil)
			require.NoError(t, err)
			if tc.want == "" {
				assert.Empty(t, errors)
			} else {
				assert.Contains(t, strings.Join(errors, "\n"), tc.want)
			}
		})
	}
}

func TestCompareScenario_RequiresRegisteredProviderPartsGolden(t *testing.T) {
	dir := t.TempDir()
	for file, contents := range map[string]string{
		"config.yaml":             "model: test\n",
		"expected.jsonl":          "",
		"expected-requests.jsonl": "",
	} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, file), []byte(contents), 0o600))
	}
	tc := TestCase{Dir: dir, Provider: "bedrock"}
	_, err := CompareScenario(tc, ScenarioResult{}, nil, true, nil)
	require.ErrorContains(t, err, providerPartsFile)
	require.ErrorIs(t, err, os.ErrNotExist)
}

func TestCompareScenario_GatewayFixedProviderError(t *testing.T) {
	for _, tc := range []struct {
		name, direct string
		gateway      bool
		change       func(part, fields map[string]any)
		matches      bool
	}{
		{name: "exact public error matches local oracle", gateway: true, matches: true},
		{name: "direct lane retains error details"},
		{name: "native oracle retains error details", gateway: true, direct: `{"message":"native failure","code":"native_code"}`},
		{name: "wrong code", gateway: true, change: func(_, fields map[string]any) { fields["code"] = "other" }},
		{name: "wrong message", gateway: true, change: func(_, fields map[string]any) { fields["message"] = "private" }},
		{name: "wrong type", gateway: true, change: func(_, fields map[string]any) { fields["type"] = "rate_limit_exceeded" }},
		{name: "extra error field", gateway: true, change: func(_, fields map[string]any) { fields["statusCode"] = 500 }},
		{name: "structured oracle must not hide added Gateway status", gateway: true, direct: `{"type":"internal_server_error","message":"provider stream error","code":"provider_error"}`, change: func(_, fields map[string]any) { fields["statusCode"] = 500 }},
		{name: "structured oracle must not hide added Gateway retryability", gateway: true, direct: `{"type":"internal_server_error","message":"provider stream error","code":"provider_error"}`, change: func(_, fields map[string]any) { fields["isRetryable"] = true }},
		{name: "extra part field", gateway: true, change: func(part, _ map[string]any) { part["metadata"] = true }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			want := `{"type":"error"}`
			if tc.direct != "" {
				want = `{"type":"error","error":` + tc.direct + `}`
			}
			for file, contents := range map[string]string{
				"config.yaml": "model: test\n", "expected.jsonl": "", "expected-requests.jsonl": "",
				providerPartsFile: `{"parts":[` + want + `]}` + "\n",
			} {
				require.NoError(t, os.WriteFile(filepath.Join(dir, file), []byte(contents), 0o600))
			}
			fields := map[string]any{"type": "internal_server_error", "message": "provider stream error", "code": "provider_error"}
			part := map[string]any{"type": "error", "error": fields}
			if tc.change != nil {
				tc.change(part, fields)
			}
			result := ScenarioResult{ProviderParts: []providerPartsCall{{part}}}
			mismatches, err := CompareScenario(TestCase{Dir: dir, Provider: "openai"}, result, nil, tc.gateway, nil)
			require.NoError(t, err)
			if tc.matches {
				assert.Empty(t, mismatches)
			} else {
				require.Len(t, mismatches, 1)
				assert.Contains(t, mismatches[0], "provider parts differ")
			}
		})
	}
}

func TestCompareScenario_ExpectedSchemaRejection(t *testing.T) {
	for _, tc := range []struct {
		name    string
		failure outputFailure
		object  any
		golden  bool
		want    string
	}{
		{name: "schema rejection", failure: outputSchemaValidation},
		{name: "no rejection", want: "expected a schema-validation error"},
		{name: "unrelated failure", failure: outputOtherFailure, want: "expected a schema-validation error"},
		{name: "unexpected value", failure: outputSchemaValidation, object: map[string]any{}, want: "unexpected parsed structured output"},
		{name: "unexpected golden", failure: outputSchemaValidation, golden: true, want: "expected-object.json must be absent"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			files := map[string]string{
				"config.yaml":             "model: test\nexpectOutputValidationError: true\n",
				"expected.jsonl":          "",
				"expected-requests.jsonl": "",
			}
			if tc.golden {
				files["expected-object.json"] = "null"
			}
			for file, contents := range files {
				require.NoError(t, os.WriteFile(filepath.Join(dir, file), []byte(contents), 0o600))
			}
			mismatches, err := CompareScenario(TestCase{Dir: dir}, ScenarioResult{Object: tc.object, OutputFailure: tc.failure}, nil, true, nil)
			require.NoError(t, err)
			if tc.want == "" {
				assert.Empty(t, mismatches)
			} else {
				assert.Contains(t, strings.Join(mismatches, "\n"), tc.want)
			}
		})
	}
}

func TestCompareScenario_UnaryAndEarlyFailure(t *testing.T) {
	dir := filepath.Join("bedrock", "upstream", "json-tool-with-answer")
	data, err := os.ReadFile(filepath.Join(dir, "expected-generate.json"))
	require.NoError(t, err)
	var generate any
	require.NoError(t, json.Unmarshal(data, &generate))
	requests, err := LoadExpectedRequests(filepath.Join(dir, "expected-requests.jsonl"))
	require.NoError(t, err)
	errors, err := CompareScenario(TestCase{Dir: dir}, ScenarioResult{Generate: generate}, requests, true, nil)
	require.NoError(t, err)
	assert.Empty(t, errors)
	errors, err = CompareScenario(TestCase{Dir: dir}, ScenarioResult{Error: "unsupported"}, nil, true, nil)
	require.NoError(t, err)
	combined := strings.Join(errors, "\n")
	assert.Contains(t, combined, "expected-generate.json")
	assert.Contains(t, combined, "unexpected execution error")
	assert.Contains(t, combined, "request count mismatch")
}

func TestCompareScenario_OperatorResponsesExpectation(t *testing.T) {
	dir := t.TempDir()
	for file, contents := range map[string]string{
		"config.yaml":             "model: test\noperation: generate\n",
		"expected-generate.json":  "{}",
		"expected-requests.jsonl": `{"method":"POST","path":"/v1/responses","headers":{},"body":{"model":"test","include":["file_search_call.results"],"input":[{"type":"item_reference","id":"item_1"}]}}` + "\n",
	} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, file), []byte(contents), 0o600))
	}
	reference := []string{`{"model":"ignored","store":false,"include":["file_search_call.results","reasoning.encrypted_content"],"input":[{"role":"assistant","content":"history"}]}`}
	for _, tc := range []struct {
		name, body, provider string
		gateway              bool
		failure              string
	}{
		{"stateless OpenAI", `{"model":"test","store":false,"include":["reasoning.encrypted_content","file_search_call.results"],"input":[{"role":"assistant","content":"history"}]}`, "openai", true, ""},
		{"stateless Mantle", `{"model":"test","store":false,"include":["reasoning.encrypted_content","file_search_call.results"],"input":[{"role":"assistant","content":"history"}]}`, "bedrock-mantle", true, ""},
		{"wrong model", `{"model":"ignored","store":false,"include":["reasoning.encrypted_content","file_search_call.results"],"input":[{"role":"assistant","content":"history"}]}`, "openai", true, "body mismatch"},
		{"missing store", `{"model":"test","include":["reasoning.encrypted_content","file_search_call.results"],"input":[{"role":"assistant","content":"history"}]}`, "openai", true, "body mismatch"},
		{"missing original include", `{"model":"test","store":false,"include":["reasoning.encrypted_content"],"input":[{"role":"assistant","content":"history"}]}`, "openai", true, "body mismatch"},
		{"stored reference", `{"model":"test","store":false,"include":["reasoning.encrypted_content","file_search_call.results"],"input":[{"type":"item_reference","id":"item_1"}]}`, "openai", true, "body mismatch"},
		{"wrong lane", `{}`, "openai", false, "requires a Gateway Responses row"},
		{"wrong backend", `{}`, "openai-compatible", true, "requires a Gateway Responses row"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testCase := TestCase{Dir: dir, Provider: tc.provider}
			requests := []RequestSnapshot{{Method: "POST", Path: "/v1/responses", Headers: map[string]string{}, Body: json.RawMessage(tc.body)}}
			errors, err := CompareScenario(testCase, ScenarioResult{Generate: map[string]any{}}, requests, tc.gateway, reference)
			if tc.failure == "requires a Gateway Responses row" {
				require.ErrorContains(t, err, tc.failure)
				return
			}
			require.NoError(t, err)
			if tc.failure == "" {
				assert.Empty(t, errors)
			} else {
				require.Len(t, errors, 1)
				assert.Contains(t, errors[0], tc.failure)
			}
		})
	}
}

func TestApplyOperatorResponsesExpectation_InvalidReference(t *testing.T) {
	for _, tc := range []struct{ name, body, want string }{
		{"missing input", `{"store":false}`, "input array"},
		{"non-array input", `{"store":false,"input":"history"}`, "input array"},
		{"non-array include", `{"store":false,"input":[],"include":"reasoning.encrypted_content"}`, "include array"},
		{"non-string include item", `{"store":false,"input":[],"include":[true]}`, "include array"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := map[string]any{"input": []any{"history"}}
			err := applyOperatorResponsesExpectation([]RequestSnapshot{{Body: body}}, []string{tc.body})
			require.ErrorContains(t, err, tc.want)
			assert.Equal(t, map[string]any{"input": []any{"history"}}, body)
		})
	}
}

func TestCompareScenario_GatewayExecutionMetadata(t *testing.T) {
	output := func(metadata map[string]any) map[string]any {
		result := map[string]any{"finishReason": map[string]any{"unified": "stop"}}
		if metadata != nil {
			result["providerMetadata"] = metadata
		}
		return result
	}
	execution := map[string]any{"attempts": []any{map[string]any{"outcome": "selected"}}}
	native := map[string]any{"anthropic": map[string]any{"stopSequence": nil}}
	routing := map[string]any{"originalModelId": "conformance/test", "modelAttemptCount": 1}
	for _, tc := range []struct {
		name     string
		expected map[string]any
		actual   map[string]any
		gateway  bool
		mismatch bool
	}{
		{"gateway lane ignores execution", nil, map[string]any{"gateway": map[string]any{"execution": execution}}, true, false},
		{"gateway lane ignores routing published with execution", nil, map[string]any{"gateway": map[string]any{"execution": execution, "routing": routing}}, true, false},
		{"routing without execution stays compared", nil, map[string]any{"gateway": map[string]any{"routing": routing}}, true, true},
		{"gateway lane keeps native metadata", native, map[string]any{"anthropic": native["anthropic"], "gateway": map[string]any{"execution": execution}}, true, false},
		{"direct lane stays strict", nil, map[string]any{"gateway": map[string]any{"execution": execution}}, false, true},
		{"other gateway keys stay compared", nil, map[string]any{"gateway": map[string]any{"execution": execution, "nativeMetadata": map[string]any{}}}, true, true},
		{"native difference stays compared", native, map[string]any{"anthropic": map[string]any{"stopSequence": "x"}, "gateway": map[string]any{"execution": execution}}, true, true},
	} {
		for _, operation := range []Operation{OperationStream, OperationGenerate} {
			t.Run(string(operation)+"/"+tc.name, func(t *testing.T) {
				dir := t.TempDir()
				files := map[string]string{
					"config.yaml":             "model: test\noperation: " + string(operation) + "\n",
					"expected-requests.jsonl": "",
				}
				actual, expected := output(tc.actual), output(tc.expected)
				var result ScenarioResult
				var golden any = expected
				artifact, diagnostic := "expected-generate.json", "expected-generate.json"
				if operation == OperationStream {
					actual["type"], expected["type"] = "finish", "finish"
					result.Chunks = []map[string]any{{"type": "start"}}
					result.ProviderParts = []providerPartsCall{{actual}}
					files["expected.jsonl"] = "{\"type\":\"start\"}\n"
					golden = map[string]any{"parts": []any{expected}}
					artifact, diagnostic = providerPartsFile, "provider parts differ"
				} else {
					result.Generate = actual
				}
				data, err := json.Marshal(golden)
				require.NoError(t, err)
				files[artifact] = string(data) + "\n"
				for file, body := range files {
					require.NoError(t, os.WriteFile(filepath.Join(dir, file), []byte(body), 0o600))
				}
				before, err := json.Marshal(result)
				require.NoError(t, err)
				errors, err := CompareScenario(TestCase{Dir: dir}, result, nil, tc.gateway, nil)
				require.NoError(t, err)
				if tc.mismatch {
					assert.Contains(t, strings.Join(errors, "\n"), diagnostic)
				} else {
					assert.Empty(t, errors)
				}
				after, err := json.Marshal(result)
				require.NoError(t, err)
				assert.JSONEq(t, string(before), string(after), "comparison must not mutate the capture")
			})
		}
	}
}
