//go:build conformance

package openai_test

import (
	"net/http"
	"testing"

	"github.com/grafana/ai-sdk/provider"
	openaiProvider "github.com/grafana/ai-sdk/providers/openai"
	"github.com/grafana/ai-sdk/test/conformance"
	"github.com/openai/openai-go/v4/option"
)

func TestConformance(t *testing.T) {
	providerDir := "."
	cases := conformance.DiscoverTestCases(t, providerDir)

	if len(cases) == 0 {
		t.Skip("no conformance test cases found")
	}

	idGen := conformanceIDGenerator("src")

	for _, tc := range cases {
		t.Run(tc.Name, func(t *testing.T) {
			t.Parallel()
			var client *http.Client
			conformance.RunTestCaseWithServer(t, tc,
				func(baseURL string, cfg *conformance.Config) (provider.LanguageModel, error) {
					return openaiProvider.NewResponses("test-api-key", cfg.Model,
						openaiProvider.WithRequestOptions(option.WithBaseURL(baseURL+"/v1"), option.WithHTTPClient(client)),
						openaiProvider.WithGenerateID(idGen()),
					), nil
				},
				func(_ *testing.T, tc conformance.TestCase) (*conformance.TestServer, error) {
					replay, err := conformance.NewTLSReplayServer(tc.Dir, tc.Provider)
					if err != nil {
						return nil, err
					}
					client = replay.Server.Client()
					return &conformance.TestServer{
						BaseURL:      replay.Server.URL,
						RequestCount: replay.RequestCount,
						Requests:     replay.Requests,
						Close:        replay.Close,
					}, nil
				})
		})
	}
}

// conformanceIDGenerator returns a factory that, on each call, yields a fresh
// deterministic sequential ID generator with the given prefix. A fresh
// generator per test case keeps source IDs byte-stable across runs.
func conformanceIDGenerator(prefix string) func() func() string {
	return func() func() string {
		n := 0
		return func() string {
			id := prefix + "-" + itoa(n)
			n++
			return id
		}
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}
