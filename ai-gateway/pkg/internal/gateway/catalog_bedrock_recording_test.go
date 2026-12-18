package gateway

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/grafana/authlib/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGateway_SavedBedrockCustomerRecording(t *testing.T) {
	const (
		unusedAccess  = "dummy-unused-catalog"
		unusedSecret  = "dummy-unused-instance"
		unusedSession = "dummy-unused-model"
	)
	cases := []struct {
		tenant, catalog, instance, model, access, secret, session string
		redacted                                                  bool
	}{
		{"1", "demo-catalog", "primary", "amazon.nova-lite-v1:0", "dummy-saved-a", "dummy-saved-secret-a", "dummy-saved-session-a", false},
		{"2", "team-" + unusedAccess, "primary-" + unusedSecret, "amazon." + unusedSession, "dummy-saved-b", "dummy-saved-secret-b", "dummy-saved-session-b", true},
	}
	h, receiver := newRecordingHarness(t, true)
	var mu sync.Mutex
	var signed []string
	attempts := map[string]int{}
	useNativeBedrockHandler(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		attempts[r.URL.Path]++
		auth := r.Header.Get("Authorization")
		_, signature, hasSignature := strings.Cut(auth, "Signature=")
		assert.True(t, hasSignature && len(signature) == 64, "local fake must receive a signed request")
		signed = append(signed, auth, signature)
		for _, tc := range cases {
			if r.URL.Path != "/model/"+tc.model+"/converse" {
				continue
			}
			assert.Equal(t, http.MethodPost, r.Method)
			assert.True(t, strings.HasPrefix(auth, "AWS4-HMAC-SHA256 Credential="+tc.access+"/"), "wrong account on fake Converse attempt")
			assert.True(t, strings.Contains(auth, "/us-east-2/bedrock/aws4_request,"), "wrong scope on fake Converse attempt")
			assert.True(t, r.Header.Get("X-Amz-Security-Token") == tc.session, "wrong token on fake Converse attempt")
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("X-Amzn-Requestid", signature)
			_, _ = io.WriteString(w, `{"output":{"message":{"role":"assistant","content":[{"text":"synthetic-completion"}]}},"stopReason":"end_turn","usage":{"inputTokens":3,"outputTokens":2,"totalTokens":5}}`)
			return
		}
		t.Error("unexpected request to local Bedrock fake")
		w.WriteHeader(http.StatusBadRequest)
	}))
	bundle := func(access, secret, session string) map[string]string {
		t.Helper()
		data, err := json.Marshal(map[string]string{"accessKeyId": access, "secretAccessKey": secret, "sessionToken": session})
		require.NoError(t, err)
		return map[string]string{"create": string(data)}
	}
	for _, tc := range cases {
		namespace := "stacks-" + tc.tenant
		connection := map[string]string{"type": "bedrock", "region": "us-east-2"}
		doc := map[string]any{
			"metadata": map[string]string{"name": tc.catalog},
			"spec": map[string]any{
				"providers": map[string]any{tc.instance: connection, "not-routed": connection},
				"models": map[string]any{"assistant": map[string]any{
					"name": "Assistant", "primary": map[string]string{"provider": tc.instance, "model": tc.model},
				}},
			},
			"secure": map[string]any{tc.instance: bundle(tc.access, tc.secret, tc.session), "not-routed": bundle(unusedAccess, unusedSecret, unusedSession)},
		}
		data, err := json.Marshal(doc)
		require.NoError(t, err)
		code, _ := sendObject(t, t.Context(), http.MethodPost, namespacedURL(h.server.URL, namespace, "modelcatalogs"), h.namespaceToken(t, namespace), string(data))
		require.Equal(t, http.StatusCreated, code)
		user := session(h.host.AddSession(types.TypeUser, "catalog-user-canary", namespace))
		url := namespacedURL(h.server.URL, namespace, "modelcatalogs/"+tc.catalog+"/language-model")
		code, response := do(t, catalogLanguageRequest(t, url, "assistant", unaryBody, false, user))
		require.Equal(t, http.StatusOK, code)
		assert.True(t, strings.Contains(response, "synthetic-completion"))
	}
	operator := accessToken(h.serviceToken(t, testInternalService))
	code, response := do(t, languageRequest(t, t.Context(), h.url("language-model"), unaryBody, false, operator))
	require.Equal(t, http.StatusOK, code)
	assert.False(t, strings.Contains(response, "synthetic-completion"), "configured route must not use the saved inventory")
	for _, tc := range cases {
		flushRecording(t, h, tc.tenant)
	}
	operatorMetrics := h.metrics(t)
	assert.Contains(t, operatorMetrics, `model="catalog"`)
	assert.NotContains(t, operatorMetrics, "demo-catalog")
	assert.NotContains(t, operatorMetrics, "grafana_gateway_catalog_")

	mu.Lock()
	defer mu.Unlock()
	require.Len(t, signed, 4)
	assert.Equal(t, map[string]int{"/model/" + cases[0].model + "/converse": 1, "/model/" + cases[1].model + "/converse": 1}, attempts)
	for _, value := range signed {
		assert.False(t, strings.Contains(value, unusedAccess), "unused account must not sign a request")
	}
	privateValues := append([]string{unusedAccess, unusedSecret, unusedSession}, signed...)
	for _, tc := range cases {
		privateValues = append(privateValues, tc.access, tc.secret, tc.session)
	}
	checkPrivate := func(value string) {
		t.Helper()
		for _, private := range privateValues {
			assert.False(t, strings.Contains(value, private), "customer or operator telemetry contains saved credential material")
		}
	}
	checkPrivate(operatorMetrics)
	receiver.mu.Lock()
	defer receiver.mu.Unlock()
	for _, tc := range cases {
		generations := 0
		for _, span := range receiver.spans[tc.tenant] {
			checkPrivate(span.String())
			attrs := catalogPointAttrs(span.Attributes)
			if attrs["agento11y.record"].GetStringValue() != "true" {
				continue
			}
			generations++
			assert.EqualValues(t, 3, attrs["gen_ai.usage.input_tokens"].GetIntValue())
			assert.EqualValues(t, 2, attrs["gen_ai.usage.output_tokens"].GetIntValue())
			var metadata map[string]any
			require.NoError(t, json.Unmarshal([]byte(attrs["agento11y.generation.metadata"].GetStringValue()), &metadata))
			expected := map[string]any{"agento11y.sdk.content_capture_mode": "metadata_only", "gateway.candidate.position": float64(1)}
			if !tc.redacted {
				expected["gateway.catalog"] = tc.catalog
				expected["gateway.candidate.provider_instance"] = tc.instance
				expected["gateway.candidate.model"] = tc.model
			}
			assert.Equal(t, expected, metadata)
		}
		assert.Equal(t, 1, generations, "each saved call produces one marked generation")

		counts := map[string]int64{}
		for _, metric := range receiver.catalogMetrics[tc.tenant] {
			checkPrivate(metric.String())
			sum := metric.GetSum()
			require.NotNil(t, sum)
			require.Len(t, sum.DataPoints, 1)
			point := sum.DataPoints[0]
			attrs := catalogPointAttrs(point.Attributes)
			assert.EqualValues(t, 1, attrs["gateway.candidate.position"].GetIntValue())
			assert.Equal(t, "selected", attrs["gateway.candidate.outcome"].GetStringValue())
			if tc.redacted {
				assert.Len(t, attrs, 2)
				_, present := attrs["gateway.catalog"]
				assert.False(t, present, "redacted metric dimension must be absent")
			} else {
				assert.Len(t, attrs, 3)
				assert.Equal(t, tc.catalog, attrs["gateway.catalog"].GetStringValue())
			}
			counts[metric.Name] += point.GetAsInt()
		}
		assert.Equal(t, map[string]int64{"grafana.gateway.catalog.call.count": 1, "grafana.gateway.catalog.attempt.count": 1}, counts)
	}
}
