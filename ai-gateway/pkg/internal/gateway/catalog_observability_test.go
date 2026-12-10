package gateway

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/modelcatalog/v1alpha1"
	"github.com/grafana/authlib/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGateway_CatalogObservabilityOptOut(t *testing.T) {
	const capture = "X-Grafana-Coding-Agent-Capture"
	h, receiver := newRecordingHarness(t, true)
	h.createTeamCatalog(t)
	user := bearer(h.host.AddServiceAccount("opt-out-client", testNamespace))
	request := func(path, body string, stream bool) *http.Request {
		t.Helper()
		if path == "language-model" {
			return catalogLanguageRequest(t, h.catalogURL(path), "team", body, stream, user)
		}
		limit := "max_tokens"
		if path == "v1/chat/completions" {
			limit = "max_completion_tokens"
		}
		return chatRequest(t, h.catalogURL(path), fmt.Sprintf(`{"model":"team",%q:16,"stream":%t,"messages":[{"role":"user","content":"hi"}]}`, limit, stream), user)
	}
	invoke := func(t *testing.T, req *http.Request, stream bool, markers ...string) {
		t.Helper()
		for _, marker := range markers {
			req.Header.Add(capture, marker)
		}
		status, body := do(t, req)
		require.Equal(t, http.StatusOK, status, body)
		if stream {
			require.Contains(t, body, "second")
		} else {
			require.Contains(t, body, "hello")
		}
	}

	writer := h.serviceToken(t, testInternalService)
	objectURL := catalogURL(h.server.URL, testCatalogName)
	readCatalog := func() v1alpha1.ModelCatalog {
		status, body := sendObject(t, t.Context(), http.MethodGet, objectURL, writer, "")
		require.Equal(t, http.StatusOK, status, body)
		var object v1alpha1.ModelCatalog
		require.NoError(t, json.Unmarshal([]byte(body), &object))
		return object
	}
	setAllowed := func(allowed bool) {
		object := readCatalog()
		object.Spec.AllowClientObservabilityOptOut = &allowed
		object.Secure = nil
		body, err := json.Marshal(object)
		require.NoError(t, err)
		status, response := sendObject(t, t.Context(), http.MethodPut, objectURL, writer, string(body))
		require.Equal(t, http.StatusOK, status, response)
		assert.Equal(t, &allowed, readCatalog().Spec.AllowClientObservabilityOptOut)
	}

	require.Nil(t, readCatalog().Spec.AllowClientObservabilityOptOut)
	anonymous := session(h.host.AddSession(types.TypeAnonymous, "anon", testNamespace))
	refused := catalogLanguageRequest(t, h.catalogURL("language-model"), "team", unaryBody, false, anonymous)
	refused.Header.Set(capture, "cli")
	status, _ := do(t, refused)
	require.Equal(t, http.StatusForbidden, status)

	for _, path := range []string{"language-model", "v1/messages", "v1/chat/completions"} {
		t.Run("default allows "+path, func(t *testing.T) {
			for _, stream := range []bool{false, true} {
				invoke(t, request(path, unaryBody, stream), stream, "cli")
			}
		})
	}
	setAllowed(true)
	invoke(t, request("language-model", unaryBody, false), false, "cli")
	const optedOut = 7
	flushRecording(t, h, "1")
	func() {
		receiver.mu.Lock()
		defer receiver.mu.Unlock()
		assert.Empty(t, receiver.spans["1"])
		assert.ElementsMatch(t, []string{"grafana.gateway.catalog.call.count", "grafana.gateway.catalog.attempt.count"}, receiver.metrics["1"])
		assert.Equal(t, map[catalogPoint]int64{
			{instrument: "grafana.gateway.catalog.call.count", catalog: testCatalogName, position: 1, outcome: "selected"}:    optedOut,
			{instrument: "grafana.gateway.catalog.attempt.count", catalog: testCatalogName, position: 1, outcome: "selected"}: optedOut,
		}, collectCatalogPoints(t, receiver.catalogMetrics["1"]))
	}()
	require.Eventually(t, func() bool {
		receiver.mu.Lock()
		defer receiver.mu.Unlock()
		return len(receiver.operatorIDs) == optedOut
	}, 8*time.Second, 10*time.Millisecond)
	assert.Contains(t, h.metrics(t), `model="catalog"`)
	assert.Contains(t, h.logs.String(), `"route":"catalog_anthropic_messages"`)

	for _, tc := range []struct {
		name    string
		markers []string
	}{
		{name: "absent"},
		{name: "reserved", markers: []string{"gateway"}},
		{name: "unknown", markers: []string{"client"}},
		{name: "wrong case", markers: []string{"CLI"}},
		{name: "duplicate", markers: []string{"cli", "cli"}},
		{name: "combined", markers: []string{"cli, cli"}},
	} {
		t.Run("records with "+tc.name, func(t *testing.T) {
			invoke(t, request("language-model", unaryBody, false), false, tc.markers...)
		})
	}
	bodyCopy := strings.TrimSuffix(unaryBody, "}") + `,"headers":{"x-grafana-coding-agent-capture":"cli","X-Provider-Example":"kept"}}`
	invoke(t, request("language-model", bodyCopy, false), false)
	invoke(t, recordingBYOKRequest(t, h, testNamespace, false), false, "cli")
	setAllowed(false)
	for _, stream := range []bool{false, true} {
		invoke(t, request("language-model", unaryBody, stream), stream, "cli")
	}

	flushRecording(t, h, "1")
	receiver.mu.Lock()
	assert.Len(t, receiver.spans["1"], 10)
	assert.EqualValues(t, 10, receiver.durations["1"][""])
	receiver.mu.Unlock()

	h.anthropic.mu.Lock()
	defer h.anthropic.mu.Unlock()
	require.Len(t, h.anthropic.headers, optedOut+10)
	assert.JSONEq(t, h.anthropic.bodies[optedOut], h.anthropic.bodies[0], "the CLI marker does not change the provider request body")
	kept := 0
	for _, headers := range h.anthropic.headers {
		assert.Empty(t, headers.Values(capture))
		if headers.Get("X-Provider-Example") == "kept" {
			kept++
		}
	}
	assert.Equal(t, 1, kept)
}
