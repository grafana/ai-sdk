package grafana

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDecodeResponse_OpaqueJSON(t *testing.T) {
	const opaque = `{"requestId":9007199254740993,"Model":"provider/model"}`
	const metadata = `"providerMetadata":{"OddCase":` + opaque + `}`
	const finish = `"finishReason":{"unified":"stop"},"usage":{"inputTokens":{},"outputTokens":{},"raw":` + opaque + `}`
	result, err := decodeGenerate([]byte(`{"content":[{"type":"text","text":"",` + metadata + `}],` + finish + `,` + metadata + `}`))
	require.NoError(t, err)
	require.Len(t, result.Content, 1)
	assert.Equal(t, opaque, string(result.Content[0].ProviderMetadata["OddCase"]))
	assert.Equal(t, opaque, string(result.ProviderMetadata["OddCase"]))
	assert.Equal(t, opaque, string(result.Usage.Raw))

	part, err := decodeStreamPart([]byte(`{"type":"finish",` + finish + `,` + metadata + `}`))
	require.NoError(t, err)
	assert.Equal(t, opaque, string(part.ProviderMetadata["OddCase"]))
	require.NotNil(t, part.Usage)
	assert.Equal(t, opaque, string(part.Usage.Raw))

	part, err = decodeStreamPart([]byte(`{"type":"raw","rawValue":` + opaque + `}`))
	require.NoError(t, err)
	assert.Equal(t, opaque, string(part.RawValue))
}
