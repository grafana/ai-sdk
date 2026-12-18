package gateway

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/clientagent"
	"github.com/grafana/authlib/types"
	"github.com/prometheus/common/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
)

func TestGateway_CodingAgentCustomerRecording(t *testing.T) {
	const (
		accountID    = 710028
		accountUID   = "service-identity-canary"
		nativeID     = "native-session-canary"
		openSession  = "X-Opencode-Session-Id"
		agentMarker  = "X-Grafana-Coding-Agent"
		piSession    = "X-Session-Affinity"
		codexSession = "Session-Id"
	)
	var mu sync.Mutex
	reads := map[string]int{}
	slowCanceled := make(chan struct{})
	mux := http.NewServeMux()
	issuer := recordingTLS(t, mux.ServeHTTP)
	mux.HandleFunc("GET /instances/{stack}", func(w http.ResponseWriter, req *http.Request) {
		assert.Equal(t, "Bearer fake-stack-reader", req.Header.Get("Authorization"))
		_, _ = fmt.Fprintf(w, `{"url":%q}`, issuer.URL+"/stack/"+req.PathValue("stack"))
	})
	mux.HandleFunc("GET /stack/{stack}/api/serviceaccounts/{id}", func(w http.ResponseWriter, req *http.Request) {
		stack := req.PathValue("stack")
		mu.Lock()
		reads[stack]++
		mu.Unlock()
		assert.Equal(t, "grafana-stacks-"+stack, req.Header.Get("X-Access-Token"))
		assert.Empty(t, req.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		if req.PathValue("id") == fmt.Sprint(accountID+2) {
			<-req.Context().Done()
			close(slowCanceled)
			return
		}
		if req.PathValue("id") != fmt.Sprint(accountID) {
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"message":"unknown account"}`)
			return
		}
		owner := map[string]string{"1": "alice_UID", "2": "bob_UID"}[stack]
		_, _ = fmt.Fprintf(w, `{"id":%d,"orgId":1,"uid":%q,"name":%q,"login":"login-canary"}`,
			accountID, accountUID, "coding-agent-"+owner)
	})
	h, recv := newRecordingHarnessWithEnv(t, false, http.StatusNotFound, map[string]string{
		"GF_PLUGIN_GRAFANA_COM_API_URL": issuer.URL, "GF_PLUGIN_GRAFANA_COM_API_TOKEN": "fake-stack-reader",
	})
	for _, target := range []struct{ stack, catalog string }{{"1", "team"}, {"1", "other"}, {"2", "team"}} {
		ns := "stacks-" + target.stack
		doc := fmt.Sprintf(`{"metadata":{"name":%q},"spec":{
			"providers":{"primary":{"type":"anthropic"},"backup":{"type":"anthropic"}},
			"models":{"logical":{"name":"Logical","primary":{"provider":"primary","model":"native-primary"},"fallback":[{"provider":"backup","model":"native-backup"}]}}},
			"secure":{"primary":{"create":%q},"backup":{"create":%q}}}`, target.catalog, endpointCatalogKey, routeCatalogKey)
		code, body := sendObject(t, t.Context(), http.MethodPost, namespacedURL(h.server.URL, ns, "modelcatalogs"), h.namespaceToken(t, ns), doc)
		require.Equal(t, http.StatusCreated, code, body)
	}
	account := func(id int64, uid, stack string) credential {
		return bearer(h.host.AddServiceAccountWithID(id, uid, "stacks-"+stack))
	}
	primary := account(accountID, accountUID, "1")
	claude := http.Header{claudeSessionHeader: {nativeID}}
	subagent := http.Header{claudeSessionHeader: {nativeID}, claudeClassHeader: {"subagent"}}
	open := http.Header{openSession: {nativeID}, "X-Opencode-Parent-Session-Id": {"parent-canary"}}
	pi := http.Header{agentMarker: {"pi"}, piSession: {nativeID}}
	request := func(ctx context.Context, stack, catalog string, auth credential, headers http.Header, chat, stream bool) *http.Request {
		path, limit := "v1/messages", "max_tokens"
		if chat {
			path, limit = "v1/chat/completions", "max_completion_tokens"
		}
		body := fmt.Sprintf(`{"model":"logical",%q:16,"stream":%t,"messages":[{"role":"user","content":"test"}]}`, limit, stream)
		url := namespacedURL(h.server.URL, "stacks-"+stack, "modelcatalogs/"+catalog+"/"+path)
		req := chatRequest(t, url, body, auth).WithContext(ctx)
		for key, values := range headers {
			req.Header[key] = values
		}
		return req
	}
	call := func(stack, catalog string, auth credential, headers http.Header, chat, stream bool) string {
		t.Helper()
		status, body := do(t, request(t.Context(), stack, catalog, auth, headers, chat, stream))
		require.Equal(t, http.StatusOK, status, body)
		if stream {
			assert.Contains(t, body, "second")
		} else {
			assert.Contains(t, body, "hello")
		}
		return body
	}
	generic := call("1", "team", primary, nil, false, false)
	assert.Equal(t, generic, call("1", "team", primary, claude, false, false))
	h.anthropic.failModel.Store("native-primary")
	call("1", "team", primary, subagent, false, true)
	h.anthropic.failModel.Store("")
	volatileChat := regexp.MustCompile(`"id":"[^"]*"|"created":[0-9]+`)
	for _, stream := range []bool{false, true} {
		first := int(h.anthropic.requests.Load())
		control := volatileChat.ReplaceAllString(call("1", "team", primary, http.Header{piSession: {nativeID}}, true, stream), "")
		for _, hint := range []http.Header{open, pi} {
			got := volatileChat.ReplaceAllString(call("1", "team", primary, hint, true, stream), "")
			assert.Equal(t, control, got, "hint does not change Chat Completions response")
		}
		h.anthropic.mu.Lock()
		assert.Equal(t, h.anthropic.bodies[first], h.anthropic.bodies[first+1])
		assert.Equal(t, h.anthropic.bodies[first], h.anthropic.bodies[first+2])
		assert.Equal(t, h.anthropic.headers[first], h.anthropic.headers[first+1])
		assert.Equal(t, h.anthropic.headers[first], h.anthropic.headers[first+2])
		h.anthropic.mu.Unlock()
	}
	for _, stream := range []bool{false, true} {
		url := namespacedURL(h.server.URL, "stacks-1", "modelcatalogs/team/v1/responses")
		body := fmt.Sprintf(`{"model":"logical","input":"test","store":false,"stream":%t,"max_output_tokens":16}`, stream)
		req := chatRequest(t, url, body, primary)
		req.Header.Set(agentMarker, "codex")
		req.Header.Set(codexSession, nativeID)
		status, response := do(t, req)
		require.Equal(t, http.StatusOK, status, response)
	}
	wire := func(hints http.Header) string {
		req := catalogLanguageRequest(t, h.catalogURL("language-model"), "logical", streamedCatalogBody, false, primary)
		for key, values := range hints {
			req.Header[key] = values
		}
		status, body := do(t, req)
		require.Equal(t, http.StatusOK, status, body)
		return body
	}
	wireControl := wire(nil)
	for _, hint := range []http.Header{open, pi} {
		assert.Equal(t, wireControl, wire(hint))
	}
	call("1", "other", primary, claude, false, false)
	call("1", "team", account(accountID, "wrong-uid-canary", "1"), claude, false, false)
	call("1", "team", account(accountID+1, "miss-uid-canary", "1"), claude, false, false)
	call("1", "team", account(accountID+2, "slow-uid-canary", "1"), claude, false, false)
	call("1", "team", session(h.host.AddSession(types.TypeUser, accountUID, "stacks-1")), claude, false, false)
	call("2", "team", account(accountID, accountUID, "2"), claude, false, false)

	release := h.anthropic.hold()
	defer close(release)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	response, err := http.DefaultClient.Do(request(ctx, "1", "team", primary, claude, false, true))
	require.NoError(t, err)
	reader := bufio.NewReader(response.Body)
	for {
		line, err := reader.ReadString('\n')
		require.NoError(t, err)
		if strings.Contains(line, "first") {
			break
		}
	}
	cancel()
	_ = response.Body.Close()
	select {
	case <-h.anthropic.canceled:
	case <-time.After(5 * time.Second):
		t.Fatal("provider did not observe cancellation")
	}
	require.Eventually(t, func() bool {
		flushRecording(t, h, "1")
		recv.mu.Lock()
		defer recv.mu.Unlock()
		return len(recv.spans["1"]) == 20
	}, 5*time.Second, 20*time.Millisecond)
	flushRecording(t, h, "2")
	select {
	case <-slowCanceled:
	case <-time.After(time.Second):
		t.Fatal("stalled owner lookup did not time out")
	}
	mu.Lock()
	assert.Equal(t, map[string]int{"1": 4, "2": 1}, reads, "one read per stack, SA ID and UID, not per call")
	mu.Unlock()

	recv.mu.Lock()
	defer recv.mu.Unlock()
	var generics int
	type observation struct{ stack, agent, conversation, owner string }
	observed := map[observation]int{}
	ids := map[string]bool{}
	for _, stack := range []string{"1", "2"} {
		for _, span := range recv.spans[stack] {
			attrs := catalogPointAttrs(span.Attributes)
			var metadata map[string]any
			raw := attrs["agento11y.generation.metadata"].GetStringValue()
			require.NoError(t, json.Unmarshal([]byte(raw), &metadata))
			assert.NotContains(t, raw, "canary")
			assert.NotContains(t, span.String(), fmt.Sprint(accountID))
			assert.NotContains(t, span.String(), nativeID)
			id := attrs["agento11y.generation.id"].GetStringValue()
			assert.NotEmpty(t, id)
			assert.False(t, ids[id])
			ids[id] = true
			if span.GetStatus().GetCode() != tracepb.Status_STATUS_CODE_ERROR {
				stream := attrs["gen_ai.request.stream"].GetBoolValue()
				output := int64(1)
				if stream {
					output = 2
				}
				assert.EqualValues(t, 1, attrs["gen_ai.usage.input_tokens"].GetIntValue())
				assert.Equal(t, output, attrs["gen_ai.usage.output_tokens"].GetIntValue())
				reasons := attrs["gen_ai.response.finish_reasons"].GetArrayValue().GetValues()
				if assert.Len(t, reasons, 1) {
					assert.Equal(t, "stop", reasons[0].GetStringValue())
				}
			}
			agent := attrs["gen_ai.agent.name"].GetStringValue()
			conversation := attrs["gen_ai.conversation.id"].GetStringValue()
			owner, _ := metadata["agento11y.user.id"].(string)
			if agent == "" {
				assert.NotEmpty(t, conversation)
				assert.Empty(t, owner)
				generics++
				continue
			}
			assert.Regexp(t, "^[0-9a-f]{64}$", conversation)
			observed[observation{stack, agent, conversation, owner}]++
			if agent == "claude-code/subagent" {
				assert.Equal(t, float64(2), metadata["gateway.candidate.position"])
				assert.Equal(t, "native-backup", metadata["gateway.candidate.model"])
				assert.True(t, attrs["gen_ai.request.stream"].GetBoolValue())
			}
		}
	}
	assert.Equal(t, 6, generics)
	want := map[observation]int{}
	for _, tc := range []struct {
		stack, catalog, uid, owner string
		hint                       clientagent.Hints
		count                      int
	}{
		{"1", "team", accountUID, "alice_UID", clientagent.Hints{Agent: clientagent.ClaudeCode}, 2},
		{"1", "team", accountUID, "alice_UID", clientagent.Hints{Agent: clientagent.ClaudeCode, Class: clientagent.Subagent}, 1},
		{"1", "team", accountUID, "alice_UID", clientagent.Hints{Agent: clientagent.OpenCode}, 2},
		{"1", "team", accountUID, "alice_UID", clientagent.Hints{Agent: clientagent.Pi}, 2},
		{"1", "team", accountUID, "alice_UID", clientagent.Hints{Agent: clientagent.Codex}, 2},
		{"1", "other", accountUID, "alice_UID", clientagent.Hints{Agent: clientagent.ClaudeCode}, 1},
		{"1", "team", "wrong-uid-canary", "", clientagent.Hints{Agent: clientagent.ClaudeCode}, 1},
		{"1", "team", "miss-uid-canary", "", clientagent.Hints{Agent: clientagent.ClaudeCode}, 1},
		{"1", "team", "slow-uid-canary", "", clientagent.Hints{Agent: clientagent.ClaudeCode}, 1},
		{"2", "team", accountUID, "bob_UID", clientagent.Hints{Agent: clientagent.ClaudeCode}, 1},
	} {
		tc.hint.SessionID = nativeID
		conversation, agent := tc.hint.Attribution("service-account:"+tc.uid, tc.catalog)
		want[observation{tc.stack, agent, conversation, tc.owner}] = tc.count
	}
	userConversation, _ := (clientagent.Hints{Agent: clientagent.ClaudeCode, SessionID: nativeID}).Attribution("user:"+accountUID, "team")
	want[observation{"1", "claude-code", userConversation, ""}] = 1
	assert.Equal(t, want, observed)
	assert.EqualValues(t, 1, recv.durations["1"]["canceled"])
	type series struct{ agent, tokenType string }
	type measured struct {
		count uint64
		sum   float64
	}
	for _, stack := range []string{"1", "2"} {
		got := map[series]measured{}
		for _, point := range recv.tokenMetrics[stack] {
			prom := map[string]string{}
			for _, kv := range point.Attributes {
				prom[model.EscapeName(kv.Key, model.UnderscoreEscaping)] = kv.Value.GetStringValue()
			}
			assert.Equal(t, "chat", prom["gen_ai_operation_name"])
			assert.Equal(t, "inclusive", prom["gen_ai_token_semantics"])
			assert.Contains(t, []string{"input", "output"}, prom["gen_ai_token_type"])
			agent := prom["gen_ai_agent_name"]
			if agent == "" {
				assert.Len(t, prom, 3)
			} else {
				assert.Len(t, prom, 4)
			}
			key := series{agent, prom["gen_ai_token_type"]}
			assert.NotContains(t, got, key)
			got[key] = measured{point.GetCount(), point.GetSum()}
		}
		want := map[series]measured{{"claude-code", "input"}: {1, 1}, {"claude-code", "output"}: {1, 1}}
		if stack == "1" {
			want = map[series]measured{
				{"", "input"}: {6, 6}, {"", "output"}: {6, 7},
				{"claude-code", "input"}: {8, 8}, {"claude-code", "output"}: {7, 8},
				{"opencode", "input"}: {2, 2}, {"opencode", "output"}: {2, 3},
				{"pi", "input"}: {2, 2}, {"pi", "output"}: {2, 3},
				{"codex", "input"}: {2, 2}, {"codex", "output"}: {2, 3},
			}
		}
		assert.Equal(t, want, got, "measured tokens for stack %s", stack)
	}
	for _, surface := range []string{h.metrics(t), h.logs.String()} {
		for _, forbidden := range []string{nativeID, "parent-canary", "alice_UID", "bob_UID", "gen_ai_agent_name", "gen_ai_token_semantics"} {
			assert.NotContains(t, surface, forbidden)
		}
	}
	h.anthropic.mu.Lock()
	defer h.anthropic.mu.Unlock()
	for i, headers := range h.anthropic.headers {
		for _, name := range []string{claudeSessionHeader, claudeClassHeader, openSession, "X-Opencode-Parent-Session-Id", agentMarker, piSession, codexSession} {
			assert.NotContains(t, headers, name)
		}
		assert.NotContains(t, h.anthropic.bodies[i], nativeID)
	}
}
