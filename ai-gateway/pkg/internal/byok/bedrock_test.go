package byok

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/signer/v4"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/config"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/outbound"
	"github.com/grafana/ai-sdk/ai-gateway/pkg/internal/routing"
	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const bedrockKeys = `"accessKeyId":"BYOKDUMMY001","secretAccessKey":"bedrock-dummy-secret-1"`

func TestDecodeRequest_BedrockRegions(t *testing.T) {
	const profile = "arn:aws:bedrock:eu-west-1:123456789012:application-inference-profile/test"
	for _, tc := range []struct{ name, fields, region string }{
		{"default", ``, "us-east-1"},
		{"null", `,"region":null,"baseURL":null`, "us-east-1"},
		{"empty", `,"region":"","baseURL":""`, "us-east-1"},
		{"native equivalent", `,"Region":"us-west-2","BaseURL":"HTTPS://BEDROCK-RUNTIME.us-west-2.amazonaws.com/"`, "us-west-2"},
		{"partition", `,"region":"cn-north-1","baseURL":"https://bedrock-runtime.cn-north-1.amazonaws.com.cn"`, "cn-north-1"},
		{"duplicate region", `,"region":"us-east-2","Region":"us-west-1"`, "us-west-1"},
		{"additive", `,"future":{"sessionToken":"ignored here"},"modelMappings":[]`, "us-east-1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := fmt.Sprintf(`{"byok":{"bedrock":[{%s%s}],"openai":[{"APIKEY":"openai-dummy","SecretAccessKey":17}]},"models":["openai/backup","bedrock/other"]}`, bedrockKeys, tc.fields)
			got, err := decodeGateway("bedrock/"+profile, json.RawMessage(raw))
			require.NoError(t, err)
			require.Len(t, got.Destinations, 3)
			destination := got.Destinations[0]
			assert.Equal(t, profile, destination.Model)
			require.Len(t, destination.Accounts, 1)
			assert.Equal(t, bedrockAccount{"BYOKDUMMY001", "bedrock-dummy-secret-1", tc.region}, destination.Accounts[0].bedrock)
			assert.Empty(t, destination.Accounts[0].BaseURL)
			assert.Equal(t, "openai-dummy", got.Destinations[1].Accounts[0].APIKey)
			assert.Same(t, &destination.Accounts[0], &got.Destinations[2].Accounts[0])
		})
	}
}

func TestDecodeRequest_RejectsInvalidUnusedBedrockAccount(t *testing.T) {
	list, err := outbound.ParseCustomEndpoints("https://listed.invalid,https://bedrock-runtime.us-west-2.amazonaws.com,https://bedrock-runtime.us-east-1.amazonaws.com:443,https://bedrock-runtime.us-east-1.amazonaws.com/other")
	require.NoError(t, err)
	for _, tc := range []struct {
		name, account string
		want          error
	}{
		{"missing access key", `"secretAccessKey":"do-not-echo"`, ErrInvalidRequest},
		{"missing secret", `"accessKeyId":"do-not-echo"`, ErrInvalidRequest},
		{"blank key", `"accessKeyId":"   ","secretAccessKey":"do-not-echo"`, ErrInvalidRequest},
		{"wrong key type", `"accessKeyId":1,"AccessKeyID":"later","secretAccessKey":"do-not-echo"`, ErrInvalidRequest},
		{"invalid region", bedrockKeys + `,"region":"not-a-region/do-not-echo"`, ErrInvalidRequest},
		{"listed proxy", bedrockKeys + `,"baseURL":"https://listed.invalid/do-not-echo"`, ErrInvalidRequest},
		{"wrong listed region", bedrockKeys + `,"baseURL":"https://bedrock-runtime.us-west-2.amazonaws.com"`, ErrInvalidRequest},
		{"added listed port", bedrockKeys + `,"baseURL":"https://bedrock-runtime.us-east-1.amazonaws.com:443"`, ErrInvalidRequest},
		{"added listed path", bedrockKeys + `,"baseURL":"https://bedrock-runtime.us-east-1.amazonaws.com/other"`, ErrInvalidRequest},
		{"http", bedrockKeys + `,"baseURL":"http://bedrock-runtime.us-east-1.amazonaws.com"`, ErrInvalidRequest},
		{"url form", bedrockKeys + `,"baseURL":"https://bedrock-runtime.us-east-1.amazonaws.com?do-not-echo"`, ErrInvalidRequest},
		{"bearer", bedrockKeys + `,"apiKey":"do-not-echo"`, ErrInvalidRequest},
		{"provider", bedrockKeys + `,"credentialProvider":null`, ErrInvalidRequest},
		{"mapping", bedrockKeys + `,"modelMappings":["do-not-echo"]`, ErrInvalidRequest},
		{"session token", bedrockKeys + `,"sessionToken":"do-not-echo"`, ErrBedrockSessionToken},
		{"empty token", bedrockKeys + `,"sessionToken":""`, ErrBedrockSessionToken},
		{"null token", bedrockKeys + `,"SESSIONToken":null`, ErrBedrockSessionToken},
		{"duplicate token", bedrockKeys + `,"sessionToken":"do-not-echo","SESSIONToken":null`, ErrBedrockSessionToken},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := `{"byok":{"openai":[{"apiKey":"selected"}],"bedrock":[{` + tc.account + `}]},"only":["openai"]}`
			got, err := decodeListed("openai/primary", json.RawMessage(raw), list)
			require.ErrorIs(t, err, tc.want)
			assert.NotContains(t, err.Error(), "do-not-echo")
			assert.NotContains(t, err.Error(), "bedrock-dummy-secret-1")
			assert.Zero(t, got)
		})
	}
}

func TestDecodeRequest_TypedProviderDuplicates(t *testing.T) {
	for _, tc := range []struct{ name, entries string }{
		{"direct", `"openai":[{"apiKey":1}],"openai":[{"apiKey":"valid"}]`},
		{"bedrock", `"bedrock":[{"region":1}],"bedrock":[{` + bedrockKeys + `}]`},
		{"case-sensitive provider", `"Bedrock":[{` + bedrockKeys + `}]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := decodeGateway("openai/primary", json.RawMessage(`{"byok":{`+tc.entries+`}}`))
			require.ErrorIs(t, err, ErrInvalidRequest)
		})
	}
	got, err := decodeGateway("bedrock/primary", json.RawMessage(`{"byok":{"bedrock":[{`+bedrockKeys+`,"region":"eu-west-1"}],"bedrock":[{`+bedrockKeys+`}]}}`))
	require.NoError(t, err)
	assert.Equal(t, "us-east-1", got.Destinations[0].Accounts[0].bedrock.Region)
}

func TestDecodeRequest_MixedCredentialRefusal(t *testing.T) {
	const token = `"sessionToken":"dummy-unsupported-session"`
	validVertex, err := json.Marshal([]vertexRequestAccount{vertexTestAccount(t)})
	require.NoError(t, err)
	for _, tc := range []struct {
		name, bedrock, vertex, models string
		want                          error
	}{
		{"publisher precedes token", `[{` + bedrockKeys + `,` + token + `}]`, string(validVertex), `,"models":["vertex/google/model"]`, ErrInvalidSelector},
		{"publisher precedes singular shape", `{` + bedrockKeys + `}`, string(validVertex), `,"models":["vertex/google/model"]`, ErrInvalidSelector},
		{"singular account is not an array", `{` + bedrockKeys + `}`, string(validVertex), "", ErrInvalidRequest},
		{"earlier token array is not erased", `[{` + bedrockKeys + `,` + token + `}],"bedrock":[{` + bedrockKeys + `}]`, string(validVertex), "", ErrBedrockSessionToken},
		{"earlier malformed Vertex array is not erased", `[{` + bedrockKeys + `}]`, `[{"project":1}],"vertex":` + string(validVertex), "", ErrInvalidRequest},
		{"unused bad key fails admission", `[{` + bedrockKeys + `}]`, `[{"project":"fixture","location":"global","googleCredentials":{"clientEmail":"fixture@example.test","privateKey":"dummy-invalid"}}]`, "", ErrInvalidRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := `{"byok":{"bedrock":` + tc.bedrock + `,"vertex":` + tc.vertex + `}` + tc.models + `}`
			got, err := decodeGateway("bedrock/profile", json.RawMessage(raw))
			require.ErrorIs(t, err, tc.want)
			if tc.want == ErrInvalidRequest {
				assert.NotErrorIs(t, err, ErrInvalidSelector)
				assert.NotErrorIs(t, err, ErrBedrockSessionToken)
			}
			assert.Zero(t, got)
			assert.NotContains(t, err.Error(), "dummy-unsupported-session")
		})
	}
}

func TestNew_BedrockRequestAccounts(t *testing.T) {
	const profile = "arn:aws:bedrock:eu-west-1:123456789012:application-inference-profile/test"
	const escaped = "/model/arn%3Aaws%3Abedrock%3Aeu-west-1%3A123456789012%3Aapplication-inference-profile%2Ftest"
	const accounts = `{"byok":{"bedrock":[{` + bedrockKeys + `,"baseURL":"https://BEDROCK-RUNTIME.us-east-1.amazonaws.com/"},{"accessKeyId":"BYOKDUMMY002","secretAccessKey":"bedrock-dummy-secret-2","region":"cn-north-1"}]}}`
	for key, value := range map[string]string{
		"AWS_ACCESS_KEY_ID": "wrong-ambient-key", "AWS_SECRET_ACCESS_KEY": "wrong-ambient-secret", "AWS_SESSION_TOKEN": "wrong-ambient-token",
		"AWS_BEARER_TOKEN_BEDROCK": "wrong-ambient-bearer", "AWS_REGION": "eu-west-1", "AWS_ENDPOINT_URL_BEDROCK_RUNTIME": "https://ambient.invalid",
	} {
		t.Setenv(key, value)
	}
	for _, tc := range []struct{ status, attempts int }{{200, 1}, {401, 1}, {403, 1}, {429, 2}, {503, 2}} {
		for _, stream := range []bool{false, true} {
			t.Run(fmt.Sprintf("%d/stream=%t", tc.status, stream), func(t *testing.T) {
				var mu sync.Mutex
				calls := 0
				client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
					mu.Lock()
					defer mu.Unlock()
					calls++
					key, secret, region, authority := "BYOKDUMMY001", "bedrock-dummy-secret-1", "us-east-1", "bedrock-runtime.us-east-1.amazonaws.com"
					status := tc.status
					if calls > 1 {
						key, secret, region, authority = "BYOKDUMMY002", "bedrock-dummy-secret-2", "cn-north-1", "bedrock-runtime.cn-north-1.amazonaws.com.cn"
						status = http.StatusOK
					}
					operation := "/converse"
					if stream {
						operation = "/converse-stream"
					}
					assert.Equal(t, "https", r.URL.Scheme)
					assert.Equal(t, authority, r.URL.Host)
					assert.Equal(t, escaped+operation, r.URL.EscapedPath())
					body, err := io.ReadAll(r.Body)
					_ = r.Body.Close()
					if err != nil {
						return nil, err
					}
					assert.Contains(t, string(body), `"text":"hello"`)
					assert.NotContains(t, string(body), "BYOKDUMMY")
					assert.Empty(t, r.Header.Get("X-Amz-Security-Token"))
					assertBedrockSignature(t, r, body, aws.Credentials{AccessKeyID: key, SecretAccessKey: secret}, region)
					response := `{"output":{"message":{"role":"assistant","content":[{"text":"answer"}]}},"stopReason":"end_turn","usage":{"inputTokens":2,"outputTokens":3,"totalTokens":5}}`
					if status != http.StatusOK {
						response = `{"message":"before output"}`
					} else if stream {
						response = ""
					}
					return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(response))}, nil
				})}
				model := newTestModel(t, "bedrock/"+profile, json.RawMessage(accounts), client)
				assert.Equal(t, "bedrock", model.Provider())
				assert.Equal(t, profile, model.ModelID())
				opts := provider.CallOptions{Prompt: []provider.Message{provider.UserText("hello")}}
				if stream {
					result, err := model.DoStream(t.Context(), opts)
					if tc.status == 401 || tc.status == 403 {
						require.Error(t, err)
						assert.Nil(t, result)
					} else {
						require.NoError(t, err)
						require.NotNil(t, result)
						for range result.Stream {
						}
					}
				} else {
					result, err := model.DoGenerate(t.Context(), opts)
					if tc.status == 401 || tc.status == 403 {
						require.Error(t, err)
					} else {
						require.NoError(t, err)
						assert.JSONEq(t, `{"inputTokens":2,"outputTokens":3,"totalTokens":5}`, string(result.Usage.Raw))
					}
				}
				mu.Lock()
				assert.Equal(t, tc.attempts, calls)
				mu.Unlock()
			})
		}
	}
}

func TestNew_BedrockRoutedFallbackIsRequestOnly(t *testing.T) {
	for _, tc := range []struct {
		only  []string
		hosts []string
	}{
		{[]string{"bedrock", "openai"}, []string{"bedrock-runtime.us-east-1.amazonaws.com", "api.openai.com"}},
		{[]string{"openai"}, []string{"api.openai.com"}},
	} {
		raw := json.RawMessage(`{"byok":{"bedrock":[{` + bedrockKeys + `}],"openai":[{"apiKey":"dummy-request-openai"}]},"models":["openai/secondary","bedrock/native"],"order":["openai","bedrock"]}`)
		controls, err := routing.Decode(raw, routing.RequestAccountAccess)
		require.NoError(t, err)
		request, err := DecodeRequest(t.Context(), "bedrock/native", controls, outbound.CustomEndpoints{})
		require.NoError(t, err)
		placements, err := routing.Compose(request.Groups(), &tc.only, controls.Order, config.MaxProviderAttempts)
		require.NoError(t, err)
		var hosts []string
		client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			hosts = append(hosts, r.URL.Host)
			_ = r.Body.Close()
			response := &http.Response{Request: r, Header: http.Header{"Content-Type": {"application/json"}}}
			if r.URL.Host == "api.openai.com" {
				assert.Equal(t, "Bearer dummy-request-openai", r.Header.Get("Authorization"))
				response.StatusCode = http.StatusOK
				response.Body = io.NopCloser(strings.NewReader(`{"id":"resp_1","object":"response","status":"completed","model":"secondary","output":[{"id":"msg_1","type":"message","status":"completed","role":"assistant","content":[{"type":"output_text","text":"done","annotations":[]}]}],"usage":{"input_tokens":1,"output_tokens":1}}`))
			} else {
				assert.Contains(t, r.Header.Get("Authorization"), "Credential=BYOKDUMMY001/")
				response.StatusCode = http.StatusServiceUnavailable
				response.Body = io.NopCloser(strings.NewReader(`{"message":"before output"}`))
			}
			return response, nil
		})}
		model, err := New(request, placements, client)
		require.NoError(t, err)
		result, err := model.DoGenerate(t.Context(), provider.CallOptions{Prompt: []provider.Message{provider.UserText("hello")}})
		require.NoError(t, err)
		assert.NotEmpty(t, result.Content)
		assert.Equal(t, tc.hosts, hosts)
	}
}

func assertBedrockSignature(t *testing.T, req *http.Request, body []byte, creds aws.Credentials, region string) {
	t.Helper()
	want := req.Header.Get("Authorization")
	signTime, err := time.Parse("20060102T150405Z", req.Header.Get("X-Amz-Date"))
	if !assert.NoError(t, err) {
		return
	}
	clone := req.Clone(req.Context())
	clone.Header.Del("Authorization")
	payload := sha256.Sum256(body)
	if assert.NoError(t, v4.NewSigner().SignHTTP(context.Background(), creds, clone, hex.EncodeToString(payload[:]), "bedrock", region, signTime)) {
		assert.True(t, clone.Header.Get("Authorization") == want, "signature does not match the selected dummy account and scope")
	}
}
