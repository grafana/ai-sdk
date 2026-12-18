package nativemodel

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"testing"

	"github.com/grafana/ai-sdk/ai-gateway/internal/execution"
	"github.com/grafana/ai-sdk/internal/streamrecover"
	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBedrockEvidence_MantleRawEvidence(t *testing.T) {
	evidence := &bedrockEvidence{}
	evidence.add("dummy-signing-value")
	for _, tc := range []struct{ name, raw, want string }{
		{"AWS error", `{"__type":"aws#SignatureDoesNotMatch","message":"private canonical request"}`, mantleAuthDiagnostic},
		{"failed response", `{"type":"response.failed","response":{"error":{"code":"SignatureDoesNotMatch","message":"private canonical request"}}}`, mantleAuthDiagnostic},
		{"legacy nested error", `{"error":{"message":"dummy-signing-value"}}`, `{"error":{"message":"[REDACTED]"}}`},
		{"legacy AWS error", `{"__type":"ThrottlingException","message":"dummy-signing-value"}`, `{"__type":"ThrottlingException","message":"[REDACTED]"}`},
		{"lifecycle ID", `{"type":"response.created","response":{"id":"dummy-signing-value"}}`, `{"type":"response.created","response":{"id":"[REDACTED]"}}`},
		{"ordinary event", `{"type":"response.output_text.delta","delta":"unchanged content"}`, `{"type":"response.output_text.delta","delta":"unchanged content"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.JSONEq(t, tc.want, string(evidence.mantleRaw(json.RawMessage(tc.raw))))
		})
	}
	for _, raw := range []json.RawMessage{
		json.RawMessage(`{ "type": "response.created", "response": {"id":"resp_safe"} }`),
		json.RawMessage(`{"type":"response.created","response":{"id":"dummy-signing-value","id":"resp_safe"}}`),
	} {
		assert.Equal(t, raw, evidence.mantleRaw(raw))
	}
}

func TestBedrockEvidence_PreservesPanicSentinel(t *testing.T) {
	evidence := &bedrockEvidence{}
	part := evidence.mantlePart(streamrecover.Part())
	assert.ErrorIs(t, part.APICallError, streamrecover.ErrPanic)
}

func TestBedrockEvidence_ProtectsCurrentAttemptAndRetainsSummary(t *testing.T) {
	for _, tc := range []struct{ current, previous string }{
		{"session-current-a+", "session-other-b+"},
		{"session-other-b+", "session-current-a+"},
	} {
		t.Run(tc.current, func(t *testing.T) {
			evidence := &bedrockEvidence{}
			evidence.add("access-dummy", "secret-dummy", tc.current)
			evidence.onSigned(http.Header{"Authorization": {"AWS4-HMAC-SHA256 Credential=access-dummy, Signature=actual-dummy-signature"}})
			const detail = "Fix the requested latency setting"
			body, err := json.Marshal(map[string]string{
				"type": "ValidationException", "code": "corrected",
				"message": detail + ": " + tc.current + " " + tc.previous + " actual-dummy-signature",
			})
			require.NoError(t, err)
			native := provider.NewAPICallError(provider.APICallErrorOptions{
				StatusCode: 400, ResponseBody: string(body), Cause: errors.New("dummy internal cause"),
			})
			clean := evidence.apiError(native)
			assert.Equal(t, &execution.Failure{StatusCode: 400, Type: "ValidationException", Code: json.RawMessage(`"corrected"`),
				Message: detail + ": [REDACTED] " + tc.previous + " [REDACTED]"}, execution.Summary(clean))
			assert.False(t, clean.IsRetryable)
			assert.Empty(t, clean.ResponseBody)
			assert.Nil(t, clean.Unwrap())
			assert.Equal(t, map[string]string{"X-Amzn-Requestid": "safe-native-id"}, evidence.headers(map[string]string{
				"X-Amzn-Requestid": "safe-native-id", "X-Amz-Security-Token": tc.current,
			}))
			encoded, err := json.Marshal(clean)
			require.NoError(t, err)
			assert.NotContains(t, string(encoded), tc.current)
			assert.NotContains(t, string(encoded), "actual-dummy-signature")
		})
	}
}

func TestBedrockEvidence_RawExceptionDoesNotRetainShadowedMembers(t *testing.T) {
	evidence := &bedrockEvidence{}
	evidence.add("dummy-shadowed-token")
	raw := evidence.rawDiagnostic(json.RawMessage(`{"serviceUnavailableException":{"nested":{"key":"dummy-shadowed-token","key":"public"}}}`))
	assert.JSONEq(t, `{"serviceUnavailableException":{"nested":{"key":"public"}}}`, string(raw))
	assert.NotContains(t, string(raw), "dummy-shadowed-token")
}

func TestBedrockEvidence_HTTPAuthDiscriminatorRequiresCompleteRead(t *testing.T) {
	evidence := &bedrockEvidence{}
	headers := http.Header{"X-Amzn-Errortype": {"InvalidSignatureException"}}
	complete := evidence.apiError(provider.NewAPICallError(provider.APICallErrorOptions{
		StatusCode: 403, Message: "bedrock: HTTP 403", ResponseHeaders: headers,
	}))
	assert.Equal(t, bedrockAuthErrorMessage, complete.Message)
	for _, cause := range []error{io.ErrUnexpectedEOF, context.Canceled} {
		incomplete := evidence.apiError(provider.NewAPICallError(provider.APICallErrorOptions{
			StatusCode: 403, Message: "bedrock: incomplete HTTP response body", ResponseHeaders: headers, Cause: cause,
		}))
		assert.Equal(t, 403, incomplete.StatusCode)
		assert.Equal(t, "bedrock: incomplete HTTP response body", incomplete.Message)
		assert.False(t, incomplete.IsRetryable)
		if cause == context.Canceled {
			assert.ErrorIs(t, incomplete, cause)
		}
	}
}

func TestBedrockEvidence_AuthenticationSourceIsPrivate(t *testing.T) {
	evidence := &bedrockEvidence{}
	const source = `{"message":"credential exchange, private canonical material","code":"SignatureDoesNotMatch"}`
	got := evidence.apiError(provider.NewAPICallError(provider.APICallErrorOptions{
		Message: "credential exchange, private canonical material", StatusCode: 403, ResponseBody: source,
	}))
	assert.Equal(t, &execution.Failure{StatusCode: 403, Message: "bedrock: AWS authentication failed"}, execution.Summary(got))
	ctx := context.WithValue(t.Context(), bedrockEvidenceKey{}, evidence)
	api := provider.NewAPICallError(provider.APICallErrorOptions{StatusCode: 500, Message: "private canonical material"})
	clean, raw := protectBedrockException(ctx, "SignatureDoesNotMatch", api, json.RawMessage(`{"message":"private canonical material"}`))
	assert.Equal(t, bedrockAuthErrorMessage, clean.Message)
	assert.NotContains(t, string(raw), "private canonical material")
	legacy := evidence.apiError(provider.NewAPICallError(provider.APICallErrorOptions{StatusCode: 403, ResponseBody: `{"__type":"aws.bedrock#InvalidSignatureException","message":"private canonical material"}`}))
	assert.Equal(t, bedrockAuthErrorMessage, legacy.Message)
	ordinary := evidence.apiError(provider.NewAPICallError(provider.APICallErrorOptions{
		StatusCode: 403, ResponseBody: `{"message":"The model does not allow this feature","type":"AccessDeniedException"}`,
	}))
	assert.Equal(t, &execution.Failure{StatusCode: 403, Message: "The model does not allow this feature", Type: "AccessDeniedException"}, execution.Summary(ordinary))
}
