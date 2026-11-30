//go:build conformance

package conformance

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/grafana/ai-sdk/provider"
)

type requestTargetCase struct {
	Name         string `json:"name"`
	URL          string `json:"url"`
	ExpectedPath string `json:"expectedPath"`
}

func loadRequestTargetCases(t *testing.T) []requestTargetCase {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "request-snapshots", "cases.json"))
	require.NoError(t, err)
	var cases []requestTargetCase
	require.NoError(t, json.Unmarshal(data, &cases))
	require.NotEmpty(t, cases)
	return cases
}

func captureRequestTarget(t *testing.T, target string) RequestSnapshot {
	t.Helper()
	var req *http.Request
	if strings.Contains(target, "#") {
		parsed, err := url.Parse(target)
		require.NoError(t, err)
		req = httptest.NewRequest(http.MethodPost, "/", nil)
		req.URL = parsed
	} else {
		req = httptest.NewRequest(http.MethodPost, target, nil)
	}
	req.Header.Set("Content-Type", "application/json")
	snapshot, err := newRequestSnapshot("anthropic", req, []byte(`{}`))
	require.NoError(t, err)
	return snapshot
}

func TestRequestSnapshot_Target(t *testing.T) {
	for _, tc := range loadRequestTargetCases(t) {
		t.Run(tc.Name, func(t *testing.T) {
			assert.Equal(t, tc.ExpectedPath, captureRequestTarget(t, tc.URL).Path)
		})
	}
	t.Run("empty path", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/", nil)
		req.URL.Path = ""
		snapshot, err := newRequestSnapshot("anthropic", req, []byte(`{}`))
		require.NoError(t, err)
		assert.Equal(t, "/", snapshot.Path)
	})
}

func TestRequestSnapshot_TypeScriptGolden(t *testing.T) {
	cases := loadRequestTargetCases(t)
	expected, err := LoadExpectedRequests(filepath.Join("testdata", "request-snapshots", "expected-requests.jsonl"))
	require.NoError(t, err)
	require.Len(t, expected, len(cases))
	actual := make([]RequestSnapshot, 0, len(cases))
	for i, tc := range cases {
		require.Equal(t, tc.ExpectedPath, expected[i].Path, tc.Name)
		actual = append(actual, captureRequestTarget(t, tc.URL))
	}
	CompareRequestSnapshots(t, expected, actual)
}

func TestRequestSnapshot_QueryMismatch(t *testing.T) {
	const (
		helperEnv     = "AISDK_REQUEST_SNAPSHOT_TARGET"
		helperTimeout = 10 * time.Second
	)
	if target, ok := os.LookupEnv(helperEnv); ok {
		expected, err := LoadExpectedRequests(filepath.Join("testdata", "request-snapshots", "expected-requests.jsonl"))
		require.NoError(t, err)
		require.NotEmpty(t, expected)
		CompareRequestSnapshots(t, expected[:1], []RequestSnapshot{captureRequestTarget(t, target)})
		return
	}

	target := loadRequestTargetCases(t)[0].URL
	executable, err := os.Executable()
	require.NoError(t, err)
	for _, tc := range []struct {
		name   string
		target string
		match  bool
	}{
		{name: "matching control", target: target, match: true},
		{name: "api-version", target: strings.Replace(target, "2024-10-21", "2025-04-01-preview", 1)},
		{name: "repeated value order", target: strings.Replace(target, "feature=a&feature=b", "feature=b&feature=a", 1)},
		{name: "query missing", target: strings.SplitN(target, "?", 2)[0]},
		{name: "query escape spelling", target: strings.Replace(target, "2024-10-21", "2024%2D10%2D21", 1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), helperTimeout)
			defer cancel()
			cmd := exec.CommandContext(ctx, executable, "-test.run=^TestRequestSnapshot_QueryMismatch$")
			cmd.Env = append(os.Environ(), helperEnv+"="+tc.target)
			output, err := cmd.CombinedOutput()
			if tc.match {
				require.NoError(t, err, "%s", output)
				return
			}
			var exitErr *exec.ExitError
			require.ErrorAs(t, err, &exitErr, "%s", output)
			assert.Contains(t, string(output), "request 0 path mismatch")
		})
	}
}

func TestRequestSnapshot_BodyBoundaries(t *testing.T) {
	const helperEnv = "AISDK_REQUEST_BODY_CASE"
	data, err := os.ReadFile(filepath.Join("testdata", "request-snapshots", "body-cases.json"))
	require.NoError(t, err)
	var cases []struct {
		Name       string
		Provider   string
		Path       string
		Expected   string
		Actual     string
		Invalid    string
		Match      bool
		GoMatch    bool
		Provenance []provider.Message
	}
	require.NoError(t, json.Unmarshal(data, &cases))
	require.NotEmpty(t, cases)
	helper := os.Getenv(helperEnv)
	for _, tc := range cases {
		if helper != "" && helper != tc.Name {
			continue
		}
		t.Run(tc.Name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, tc.Path, nil)
			if tc.Invalid != "" {
				_, err := newRequestSnapshot(tc.Provider, req, []byte(tc.Invalid))
				require.ErrorContains(t, err, "decoding request JSON body")
				return
			}

			golden := filepath.Join(t.TempDir(), "expected-requests.jsonl")
			line, err := json.Marshal(RequestSnapshot{
				Method: req.Method, Path: tc.Path, Headers: map[string]string{}, Body: json.RawMessage(tc.Expected),
			})
			require.NoError(t, err)
			require.NoError(t, os.WriteFile(golden, append(line, '\n'), 0o600))
			expected, err := LoadExpectedRequests(golden)
			require.NoError(t, err)
			actual, err := newRequestSnapshot(tc.Provider, req, []byte(tc.Actual))
			require.NoError(t, err)
			actual.jsonResults = jsonToolResults(tc.Provenance)
			if helper != "" {
				CompareRequestSnapshots(t, expected, []RequestSnapshot{actual})
				return
			}

			assert.Equal(t, tc.Match || tc.GoMatch, requestBodiesEqual(expected[0], actual))
			for _, checked := range []struct {
				value any
				input string
			}{
				{expected[0].Body, tc.Expected}, {actual.Body, tc.Actual},
			} {
				preserved, err := json.Marshal(checked.value)
				require.NoError(t, err)
				assert.JSONEq(t, checked.input, string(preserved))
			}
		})
	}
	if helper == "" {
		t.Run("production comparator fails the replay on a body mismatch", func(t *testing.T) {
			executable, err := os.Executable()
			require.NoError(t, err)
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, executable, "-test.run=^TestRequestSnapshot_BodyBoundaries$")
			cmd.Env = append(os.Environ(), helperEnv+"=tool result text metadata")
			output, err := cmd.CombinedOutput()
			var exitErr *exec.ExitError
			require.ErrorAs(t, err, &exitErr, "%s", output)
			assert.Contains(t, string(output), "request 0 body mismatch")
		})
	}
}

type snapshotTestModel struct {
	provider.LanguageModel
	onStream func()
}

func (m snapshotTestModel) DoStream(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
	m.onStream()
	return &provider.StreamResult{}, nil
}

func TestRequestSnapshotModel_RequestLocalProvenance(t *testing.T) {
	const (
		plain     = `{"a":1,"b":2}`
		reordered = `{"b":2,"a":1}`
	)
	req := httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	capture := func(text string) RequestSnapshot {
		t.Helper()
		body := `{"input":[{"type":"function_call_output","call_id":"x","output":` + strconv.Quote(text) + `}]}`
		snapshot, err := newRequestSnapshot("openai", req, []byte(body))
		require.NoError(t, err)
		return snapshot
	}
	want, got := capture(plain), capture(reordered)
	message := func(output *provider.ToolResultOutput) provider.Message {
		return provider.Message{Role: provider.RoleTool, Content: []provider.ContentPart{{
			Type: provider.ContentPartTypeToolResult, ToolCallID: "x", ToolName: "test", Output: output,
		}}}
	}
	textResult := message(&provider.ToolResultOutput{Type: provider.ToolOutputText, Text: plain})
	jsonResult := message(&provider.ToolResultOutput{Type: provider.ToolOutputJSON, JSON: json.RawMessage(plain)})
	var captured, dispatch []RequestSnapshot
	model := &requestSnapshotModel{
		LanguageModel: snapshotTestModel{onStream: func() { captured = append(captured, dispatch...) }},
		requests:      func() []RequestSnapshot { return slices.Clone(captured) },
		results:       make(map[int]jsonToolResultObjects),
	}
	for _, tc := range []struct {
		prompt   []provider.Message
		requests []RequestSnapshot
	}{
		{[]provider.Message{textResult}, []RequestSnapshot{got}},
		{[]provider.Message{textResult, jsonResult}, []RequestSnapshot{got}},
		{[]provider.Message{jsonResult}, []RequestSnapshot{got}},
		{[]provider.Message{jsonResult}, []RequestSnapshot{got, got}},
	} {
		dispatch = tc.requests
		_, err := model.DoStream(t.Context(), provider.CallOptions{Prompt: tc.prompt})
		require.NoError(t, err)
	}
	var matches []bool
	for _, snapshot := range model.snapshots() {
		matches = append(matches, requestBodiesEqual(want, snapshot))
	}
	assert.Equal(t, []bool{false, false, true, false, false}, matches)
}

func TestLoadExpectedRequests_RejectsTrailingBytes(t *testing.T) {
	for _, suffix := range []string{" junk", " {}"} {
		t.Run(suffix, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "expected-requests.jsonl")
			require.NoError(t, os.WriteFile(path, []byte(`{"method":"POST","path":"/v1/messages","body":{}}`+suffix+"\n"), 0o600))
			_, err := LoadExpectedRequests(path)
			require.ErrorContains(t, err, "parsing expected request input")
		})
	}
}

func TestRequestSnapshot_BodyObjectOrderIgnored(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "http://example.test/v1/messages", nil)

	expected, err := newRequestSnapshot("anthropic", req, []byte(`{"a":1,"b":2}`))
	require.NoError(t, err)
	actual, err := newRequestSnapshot("anthropic", req, []byte(`{"b":2,"a":1}`))
	require.NoError(t, err)

	assert.Equal(t, expected.Body, actual.Body)
}

func TestRequestSnapshot_ArrayOrderEnforced(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "http://example.test/v1/messages", nil)

	expected, err := newRequestSnapshot("anthropic", req, []byte(`{"items":[1,2]}`))
	require.NoError(t, err)
	actual, err := newRequestSnapshot("anthropic", req, []byte(`{"items":[2,1]}`))
	require.NoError(t, err)

	assert.NotEqual(t, expected.Body, actual.Body)
}

func TestRequestSnapshot_HeaderNormalization(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "http://example.test/v1/messages?stream=true", nil)
	req.Header.Set("Content-Type", " application/json ")
	req.Header.Set("X-API-Key", "secret")
	req.Header.Set("User-Agent", "go-test")

	snapshot, err := newRequestSnapshot("anthropic", req, []byte(`{}`))
	require.NoError(t, err)

	assert.Equal(t, "POST", snapshot.Method)
	assert.Equal(t, "/v1/messages?stream=true", snapshot.Path)
	assert.Equal(t, map[string]string{
		"content-type": "application/json",
		"x-api-key":    redactedHeaderValue,
	}, snapshot.Headers)
}
