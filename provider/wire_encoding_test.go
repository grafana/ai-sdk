package provider

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStreamPart_WireProjection(t *testing.T) {
	off := false
	for _, tc := range []struct {
		name string
		part StreamPart
		want string
	}{
		{"empty text delta", StreamPart{Type: PartTextDelta}, `{"type":"text-delta","delta":""}`},
		{"empty reasoning delta", StreamPart{Type: PartReasoningDelta}, `{"type":"reasoning-delta","delta":""}`},
		{"empty input delta", StreamPart{Type: PartToolInputDelta}, `{"type":"tool-input-delta","delta":""}`},
		{"empty tool call input", StreamPart{Type: PartToolCall, Dynamic: &off}, `{"type":"tool-call","input":"","dynamic":false}`},
		{"empty start warnings", StreamPart{Type: PartStreamStart}, `{"type":"stream-start","warnings":[]}`},
		{"metadata uses response id and UTC milliseconds", StreamPart{
			Type:       PartResponseMeta,
			ID:         "ignored",
			ResponseID: "response",
			Timestamp:  time.Date(2026, 1, 2, 3, 4, 5, 123456789, time.FixedZone("offset", 3600)),
		}, `{"type":"response-metadata","id":"response","timestamp":"2026-01-02T02:04:05.123Z"}`},
		{"empty response id does not fall back to stream id", StreamPart{Type: PartResponseMeta, ID: "ignored"}, `{"type":"response-metadata"}`},
		{"source replaces flat fields but keeps fallback metadata", StreamPart{
			Type: PartSource, ID: "ignored", Title: "ignored", MediaType: "ignored", Filename: "ignored",
			Source:           &SourceInfo{ID: "source", SourceType: SourceTypeURL, URL: "https://example.com"},
			ProviderMetadata: ProviderMetadata{"test": json.RawMessage(`{"ok":true}`)},
		}, `{"type":"source","sourceType":"url","id":"source","url":"https://example.com","providerMetadata":{"test":{"ok":true}}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := json.Marshal(tc.part)
			require.NoError(t, err)
			assert.JSONEq(t, tc.want, string(got))
		})
	}
}

func TestStreamPart_TimestampOnlyValidatesEmittedValue(t *testing.T) {
	zero := time.Date(1, 1, 2, 0, 0, 0, 0, time.FixedZone("invalid", 24*60*60))
	require.True(t, zero.IsZero())
	got, err := json.Marshal(StreamPart{Type: PartResponseMeta, Timestamp: zero})
	require.NoError(t, err)
	assert.JSONEq(t, `{"type":"response-metadata"}`, string(got))

	_, err = json.Marshal(StreamPart{Type: PartResponseMeta, Timestamp: zero.Add(time.Second)})
	require.Error(t, err)
}

func TestStreamPart_SourceOnlyValidatesSelectedMetadata(t *testing.T) {
	invalid := ProviderMetadata{"test": json.RawMessage(`{`)}
	valid := ProviderMetadata{"test": json.RawMessage(`{"ok":true}`)}
	part := StreamPart{Type: PartSource, Source: &SourceInfo{ProviderMetadata: valid}, ProviderMetadata: invalid}
	got, err := json.Marshal(part)
	require.NoError(t, err)
	assert.JSONEq(t, `{"type":"source","providerMetadata":{"test":{"ok":true}}}`, string(got))

	part.Source.ProviderMetadata = nil
	_, err = json.Marshal(part)
	require.Error(t, err)

	part.Source.ProviderMetadata, part.ProviderMetadata = invalid, valid
	_, err = json.Marshal(part)
	require.Error(t, err)
}

func TestGenerateContentPart_WireInputPresence(t *testing.T) {
	for _, tc := range []struct {
		name string
		kind GenerateContentType
		in   json.RawMessage
		want json.RawMessage
	}{
		{"empty tool input", ContentToolCall, nil, json.RawMessage(`""`)},
		{"tool input string retains whitespace and escapes", ContentToolCall, json.RawMessage(" { \"k\": \"\\u2028\" } \n"), json.RawMessage(`" { \"k\": \"\\u2028\" } \n"`)},
		{"other part omits nil input", ContentCustom, nil, nil},
		{"other part emits raw input", ContentCustom, json.RawMessage(`{"n":9007199254740993}`), json.RawMessage(`{"n":9007199254740993}`)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dynamic := false
			data, err := json.Marshal(GenerateContentPart{Type: tc.kind, Input: tc.in, Dynamic: &dynamic})
			require.NoError(t, err)
			var fields map[string]json.RawMessage
			require.NoError(t, json.Unmarshal(data, &fields))
			assert.Equal(t, tc.want, fields["input"])
			assert.Equal(t, "false", string(fields["dynamic"]))
			assert.NotContains(t, fields, "preliminary")
		})
	}
}
