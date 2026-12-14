package openai

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/grafana/ai-sdk"
	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const responseErrorTestOutput = "data: {\"type\":\"response.output_text.delta\",\"item_id\":\"msg_1\",\"delta\":\"hi\"}\n\n"

func responseErrorTestModel(body string) provider.LanguageModel {
	return hostedToolModel(func(req *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
	})
}

func TestDoStream_TaggedMalformedErrorBeforeAndAfterHandoff(t *testing.T) {
	const malformed = `data: {"type":"error","sequence_number":1,"error":{"type":"overloaded_error"}}` + "\n\n"
	result, err := responseErrorTestModel(malformed).DoStream(t.Context(), provider.CallOptions{})
	require.Nil(t, result)
	var setup *provider.APICallError
	require.ErrorAs(t, err, &setup)
	assert.True(t, setup.IsRetryable)
	assert.Nil(t, setup.Stream)

	result, err = responseErrorTestModel(responseErrorTestOutput+malformed+responseErrorTestOutput).DoStream(t.Context(), provider.CallOptions{})
	require.NoError(t, err)
	var parts []provider.StreamPart
	for part := range result.Stream {
		parts = append(parts, part)
	}
	require.GreaterOrEqual(t, len(parts), 4)
	assert.Equal(t, []provider.StreamPartType{provider.PartError, provider.PartTextDelta, provider.PartFinish}, partTypes(parts[len(parts)-3:]))
	failure := parts[len(parts)-3]
	require.NotNil(t, failure.APICallError.Stream)
	assert.Equal(t, provider.StreamErrorDecode, failure.APICallError.Stream.Origin)
	assert.Error(t, failure.APICallError.Unwrap())
	assert.Empty(t, failure.Disposition)
}

func TestDoStream_NativeFailedFinishEvidence(t *testing.T) {
	for _, tc := range []struct {
		name, errorJSON string
		sequence        string
		incomplete      string
		serviceTier     string
		origin          provider.StreamErrorOrigin
		wantStatus      int
		wantKind        provider.UnifiedFinishReason
		wantDisposition provider.StreamDisposition
	}{
		{name: "empty native message", errorJSON: `{"message":"","code":"429"}`, origin: provider.StreamErrorProvider, wantStatus: 429, wantKind: provider.FinishReasonLength, wantDisposition: provider.StreamNativeFailedFinish},
		{name: "unknown fields do not classify stream event", errorJSON: `{"message":"busy","type":"insufficient_quota","extra":true}`, origin: provider.StreamErrorProvider, wantStatus: 500, wantKind: provider.FinishReasonLength, wantDisposition: provider.StreamNativeFailedFinish},
		{name: "malformed code", errorJSON: `{"message":"busy","code":{}}`, origin: provider.StreamErrorDecode, wantKind: provider.FinishReasonError},
		{name: "no native error", errorJSON: `null`, wantKind: provider.FinishReasonLength, wantDisposition: provider.StreamNativeFailedFinish},
		{name: "malformed sequence without native error", errorJSON: `null`, sequence: `"2"`, origin: provider.StreamErrorDecode, wantKind: provider.FinishReasonError},
		{name: "malformed reason without native error", errorJSON: `null`, incomplete: `{"reason":42}`, origin: provider.StreamErrorDecode, wantKind: provider.FinishReasonError},
		{name: "malformed service tier without native error", errorJSON: `null`, serviceTier: `42`, origin: provider.StreamErrorDecode, wantKind: provider.FinishReasonError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sequence, incomplete := tc.sequence, tc.incomplete
			if sequence == "" {
				sequence = "2"
			}
			if incomplete == "" {
				incomplete = `{"reason":"max_output_tokens","hidden_field":"not selected"}`
			}
			serviceTier := tc.serviceTier
			if serviceTier == "" {
				serviceTier = `null`
			}
			frame := `{"type":"response.failed","sequence_number":` + sequence + `,"response":{"id":"secret-id","error":` + tc.errorJSON + `,"incomplete_details":` + incomplete + `,"service_tier":` + serviceTier + `,"usage":{"input_tokens":7,"output_tokens":2,"total_tokens":9}}}`
			model := responseErrorTestModel(responseErrorTestOutput + "data: " + frame + "\n\n")
			result, err := model.DoStream(t.Context(), provider.CallOptions{})
			require.NoError(t, err)
			var failures []*provider.APICallError
			var finish provider.StreamPart
			for part := range result.Stream {
				switch part.Type {
				case provider.PartError:
					assert.Empty(t, part.Disposition)
					failures = append(failures, part.APICallError)
				case provider.PartFinish:
					finish = part
				}
			}
			require.NotNil(t, finish.FinishReason)
			assert.Equal(t, tc.wantKind, finish.FinishReason.Unified)
			assert.Equal(t, tc.wantDisposition, finish.Disposition)
			if tc.wantDisposition != "" {
				assert.Equal(t, new(7), finish.Usage.InputTokens.Total)
			}
			if tc.origin == "" {
				assert.Empty(t, failures)
			} else {
				require.Len(t, failures, 1)
				require.NotNil(t, failures[0].Stream)
				assert.Equal(t, tc.origin, failures[0].Stream.Origin)
				assert.Equal(t, tc.wantStatus, failures[0].Stream.StatusCode)
				if tc.origin == provider.StreamErrorDecode {
					assert.Error(t, failures[0].Unwrap())
					assert.Empty(t, failures[0].Stream.Data)
				} else {
					assert.Equal(t, new("response.failed"), failures[0].Stream.Type)
					assert.NotContains(t, string(failures[0].Stream.Data), "secret-id")
					assert.NotContains(t, string(failures[0].Stream.Data), "insufficient_quota")
					assert.NotContains(t, string(failures[0].Stream.Data), "hidden_field")
				}
			}
			collected, err := aisdk.GenerateText(t.Context(), model, aisdk.WithModelMessages(provider.UserText("hi")))
			if tc.origin == "" {
				require.NoError(t, err)
				assert.Equal(t, provider.FinishReasonLength, collected.FinishReason.Unified)
			} else {
				var api *provider.APICallError
				require.ErrorAs(t, err, &api)
				assert.Nil(t, collected)
				assert.Equal(t, tc.origin, api.Stream.Origin)
			}
		})
	}
}

func TestDoStream_MalformedErrorDiscriminatorIsNotProviderEvidence(t *testing.T) {
	for _, tc := range []struct {
		name, discriminator, message string
		legacyStatus                 int
	}{
		{"numeric type", `42`, `"busy"`, 429},
		{"null type", `null`, `"busy"`, 429},
		{"numeric type and empty message", `42`, `""`, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			event := `data: {"type":` + tc.discriminator + `,"error":{"message":` + tc.message + `,"code":"429"}}` + "\n\n"
			startup, err := responseErrorTestModel(event).DoStream(t.Context(), provider.CallOptions{})
			require.Nil(t, startup)
			var api *provider.APICallError
			require.ErrorAs(t, err, &api)
			assert.Equal(t, tc.legacyStatus, api.StatusCode)
			assert.True(t, api.IsRetryable)
			assert.Nil(t, api.Stream)

			model := responseErrorTestModel(responseErrorTestOutput + event)
			result, err := model.DoStream(t.Context(), provider.CallOptions{})
			require.NoError(t, err)
			var failures []provider.StreamPart
			for part := range result.Stream {
				if part.Type == provider.PartError {
					failures = append(failures, part)
				}
			}
			require.Len(t, failures, 1)
			failure := failures[0]
			require.NotNil(t, failure.APICallError)
			require.NotNil(t, failure.APICallError.Stream)
			assert.Equal(t, provider.StreamErrorDecode, failure.APICallError.Stream.Origin)
			assert.ErrorContains(t, failure.APICallError.Unwrap(), "invalid stream error event type")
			assert.Empty(t, failure.APICallError.Stream.Data)
			assert.False(t, failure.APICallError.Stream.IsRetryable)
			assert.Equal(t, tc.legacyStatus, failure.APICallError.StatusCode)
			assert.True(t, failure.APICallError.IsRetryable)
			assert.Equal(t, provider.StreamFatalFailure, failure.Disposition)
		})
	}
}

func TestNormalizedOpenAIStreamError_ValidatesNestedAndFlatUnion(t *testing.T) {
	for _, raw := range []string{
		`{"type":"error","sequence_number":2,"error":{"message":"busy","type":42,"code":"429"}}`,
		`{"type":"err\u006fr","sequence_number":2,"error":{"message":"busy","code":"429"}}`,
		`{"type":42,"error":{"message":"busy","code":"429"}}`,
		`{"type":null,"error":{"message":"busy","code":"429"}}`,
	} {
		details, err := normalizedOpenAIStreamError(json.RawMessage(raw), "error")
		assert.Nil(t, details)
		assert.Error(t, err)
	}
	details, err := normalizedOpenAIStreamError(json.RawMessage(`{"type":"error","sequence_number":2,"error":{"message":"bad","type":42},"message":"flat","code":"429"}`), "error")
	require.NoError(t, err)
	assert.Equal(t, provider.StreamErrorProvider, details.Origin)
	assert.Equal(t, 429, details.StatusCode)
	assert.Equal(t, "flat", details.Message)
	assert.JSONEq(t, `{"type":"error","sequence_number":2,"message":"flat","code":"429"}`, string(details.Data))

	legacy, err := normalizedOpenAIStreamError(json.RawMessage(`{"error":{"message":"busy","code":"429"}}`), "error")
	require.NoError(t, err)
	require.NotNil(t, legacy)
	assert.Equal(t, provider.StreamErrorProvider, legacy.Origin)
	assert.Equal(t, 429, legacy.StatusCode)
}
