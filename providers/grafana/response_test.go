package grafana

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDecodeResponse_OpaqueJSON(t *testing.T) {
	const opaque = `{"large":9007199254740993,"escaped":"\ud800<&>"}`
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

func TestDecodeResponse_DuplicateNullDiscriminators(t *testing.T) {
	const finish = `"finishReason":{"unified":"stop"},"usage":{"inputTokens":{},"outputTokens":{}}`
	for _, part := range []string{
		`{"type":"source","sourceType":"url","SourceType":null,"id":"u","url":"opaque:url"}`,
		`{"type":"file","mediaType":"text/plain","data":{"type":"data","Type":null,"data":""}}`,
	} {
		t.Run(part, func(t *testing.T) {
			_, err := decodeGenerate([]byte(`{"content":[` + part + `],` + finish + `}`))
			require.Error(t, err)
			_, err = decodeStreamPart([]byte(part))
			require.Error(t, err)
		})
	}
	const warning = `"warnings":[{"type":"other","Type":null,"message":"present"}]`
	_, err := decodeGenerate([]byte(`{"content":[],` + finish + `,` + warning + `}`))
	require.Error(t, err)
	_, err = decodeStreamPart([]byte(`{"type":"stream-start",` + warning + `}`))
	require.Error(t, err)

	const nullFinish = `"finishReason":{"unified":"stop","Unified":null},"usage":{"inputTokens":{},"outputTokens":{}}`
	_, err = decodeGenerate([]byte(`{"content":[],` + nullFinish + `}`))
	require.Error(t, err)
	_, err = decodeStreamPart([]byte(`{"type":"finish",` + nullFinish + `}`))
	require.Error(t, err)
}
