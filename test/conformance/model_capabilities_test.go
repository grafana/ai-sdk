//go:build conformance

package conformance

import (
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/grafana/ai-sdk/provider"
	"github.com/grafana/ai-sdk/providers/anthropic"
	"github.com/grafana/ai-sdk/providers/openai"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestModelCapabilityCatalogParity(t *testing.T) {
	path := os.Getenv("AI_SDK_MODEL_CAPABILITIES_REFERENCE")
	if path == "" {
		t.Skip("run mise run parity-model-capabilities to supply a fresh upstream export")
	}
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	var reference struct {
		Catalogs map[string]map[string]json.RawMessage
	}
	require.NoError(t, json.Unmarshal(data, &reference))
	lookups := map[string]func(string) (provider.ModelCapabilitiesResult, bool){
		"anthropic": anthropic.LookupModelCapabilities,
		"openai":    openai.LookupModelCapabilities,
	}
	operationTypes := map[provider.ModelOperation]provider.OperationCapabilities{
		provider.OperationLanguage:          provider.LanguageCapabilities{},
		provider.OperationEmbedding:         provider.EmbeddingCapabilities{},
		provider.OperationImage:             provider.ImageCapabilities{},
		provider.OperationTranscription:     provider.TranscriptionCapabilities{},
		provider.OperationSpeechTranslation: provider.SpeechTranslationCapabilities{},
		provider.OperationSpeech:            provider.SpeechCapabilities{},
		provider.OperationDecision:          provider.DecisionCapabilities{},
		provider.OperationRealtime:          provider.RealtimeCapabilities{},
	}
	require.Len(t, reference.Catalogs, len(lookups))
	for name, lookup := range lookups {
		t.Run(name, func(t *testing.T) {
			rows := reference.Catalogs[name]
			require.NotEmpty(t, rows)
			for id, expected := range rows {
				got, ok := lookup(id)
				if string(expected) == "null" {
					assert.False(t, ok, "%s", id)
					assert.Equal(t, provider.ModelCapabilitiesResult{}, got, "%s", id)
					continue
				}
				require.True(t, ok, "%s", id)
				for name, endpoint := range got.Endpoints {
					assert.IsType(t, operationTypes[endpoint.Operation], endpoint.Capabilities, "%s/%s", id, name)
				}
				projected := projectCatalogValue(t, reflect.ValueOf(got))
				encoded, err := json.Marshal(projected)
				require.NoError(t, err, "%s", id)
				assert.JSONEq(t, string(expected), string(encoded), "%s", id)
			}
		})
	}
}

func projectCatalogValue(t *testing.T, v reflect.Value) any {
	t.Helper()
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface:
		return projectCatalogValue(t, v.Elem())
	case reflect.Struct:
		switch value := v.Interface().(type) {
		case provider.ModelCapability:
			switch value.State {
			case provider.CapabilityUnknown:
				require.Empty(t, value.Condition)
				return "unknown"
			case provider.CapabilityUnsupported, provider.CapabilitySupported:
				require.Empty(t, value.Condition)
				return value.State == provider.CapabilitySupported
			case provider.CapabilityConditional:
				require.NotEmpty(t, value.Condition)
				return map[string]string{"condition": value.Condition}
			default:
				require.FailNow(t, "invalid support state", "%d", value.State)
			}
		case provider.ImageSizes:
			if value.Presets != nil {
				require.Empty(t, value.Description)
				return value.Presets
			}
			return map[string]string{"description": value.Description}
		}
		value := make(map[string]any, v.NumField())
		for i := range v.NumField() {
			field := v.Field(i)
			switch field.Kind() {
			case reflect.Map, reflect.Slice, reflect.Pointer:
				if field.IsNil() {
					continue
				}
			}
			name := v.Type().Field(i).Name
			if name == "ModelID" {
				name = "ModelId"
			}
			value[strings.ToLower(name[:1])+name[1:]] = projectCatalogValue(t, field)
		}
		return value
	case reflect.Map:
		value := make(map[string]any, v.Len())
		for k, item := range v.Seq2() {
			value[k.String()] = projectCatalogValue(t, item)
		}
		return value
	case reflect.Slice:
		value := make([]any, v.Len())
		for i := range v.Len() {
			value[i] = projectCatalogValue(t, v.Index(i))
		}
		return value
	case reflect.Bool, reflect.Int, reflect.String:
		return v.Interface()
	default:
		require.FailNow(t, "unexpected capability type", "%v", v.Kind())
		return nil
	}
}

func TestLookupModelCapabilities_Snapshot(t *testing.T) {
	t.Run("language", func(t *testing.T) {
		const id = "claude-sonnet-5-5"
		result, ok := anthropic.LookupModelCapabilities(id)
		require.True(t, ok)
		want, err := json.Marshal(projectCatalogValue(t, reflect.ValueOf(result)))
		require.NoError(t, err)
		endpoint := result.Endpoints[provider.EndpointMessages]
		switch caps := endpoint.Capabilities.(type) {
		case provider.LanguageCapabilities:
			require.NotEmpty(t, caps.Reasoning.Efforts)
			require.NotNil(t, caps.Tools.ComputerUse)
			caps.Reasoning.Efforts[0] = "mutated"
			caps.Tools.ComputerUse.Condition = "mutated"
		default:
			require.FailNow(t, fmt.Sprintf("unexpected capability type %T", caps))
		}
		delete(endpoint.ProviderOptions, "thinking")
		delete(result.Endpoints, provider.EndpointMessages)
		fresh, ok := anthropic.LookupModelCapabilities(id)
		require.True(t, ok)
		got, err := json.Marshal(projectCatalogValue(t, reflect.ValueOf(fresh)))
		require.NoError(t, err)
		assert.Equal(t, want, got)
	})

	t.Run("image alias", func(t *testing.T) {
		const alias = "gpt-image-2.5-flare-2026-09-08"
		result, ok := openai.LookupModelCapabilities(alias)
		require.True(t, ok)
		assert.Equal(t, alias, result.ModelID)
		switch caps := result.Endpoints[provider.EndpointImage].Capabilities.(type) {
		case provider.ImageCapabilities:
			require.NotNil(t, caps.MaxImagesPerCall)
			*caps.MaxImagesPerCall = 0
		default:
			require.FailNow(t, fmt.Sprintf("unexpected capability type %T", caps))
		}
		for _, id := range []string{alias, "gpt-image-2.5-flare"} {
			fresh, ok := openai.LookupModelCapabilities(id)
			require.True(t, ok)
			switch caps := fresh.Endpoints[provider.EndpointImage].Capabilities.(type) {
			case provider.ImageCapabilities:
				require.NotNil(t, caps.MaxImagesPerCall)
				assert.Equal(t, 10, *caps.MaxImagesPerCall)
			default:
				require.FailNow(t, fmt.Sprintf("unexpected capability type %T", caps))
			}
		}
	})
}
