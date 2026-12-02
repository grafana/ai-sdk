package nativeoptions

import (
	"encoding/json"
	"testing"

	"github.com/grafana/ai-sdk/ai-gateway/catalog"
	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/require"
)

func TestCompatible_TokenLimitFields(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want error
	}{
		{`{"maxTokensField":"max_completion_tokens"}`, nil},
		{`{"Max_tokens":1,"MAX_COMPLETION_TOKENS":2}`, nil},
		{`{"maxTokensField":"max_completion_tokens","max_tokens":100}`, catalog.ErrUnsupportedRequest},
		{`{"max_completion_tokens":100}`, catalog.ErrUnsupportedRequest},
	} {
		t.Run(tc.raw, func(t *testing.T) {
			for _, namespace := range []string{"custom-vendor", "customVendor"} {
				options := provider.ProviderOptions{namespace: provider.RawProviderOption{
					Key: namespace, Raw: json.RawMessage(tc.raw),
				}}
				require.ErrorIs(t, Compatible(provider.CallOptions{ProviderOptions: options}, "custom-vendor.chat"), tc.want)
			}
		})
	}
}
