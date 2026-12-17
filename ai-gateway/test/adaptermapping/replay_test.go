package adaptermapping

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"testing"
	"time"

	"github.com/grafana/ai-sdk/ai-gateway/anthropic/messages"
	"github.com/grafana/ai-sdk/ai-gateway/catalog"
	"github.com/grafana/ai-sdk/ai-gateway/internal/execution"
	"github.com/grafana/ai-sdk/ai-gateway/openai/chatcompletions"
	"github.com/grafana/ai-sdk/ai-gateway/openai/responses"
	wire "github.com/grafana/ai-sdk/ai-gateway/providerwire/v4"
	"github.com/grafana/ai-sdk/provider"
	"github.com/grafana/ai-sdk/providers/openai"
	"github.com/openai/openai-go/v4/option"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"
)

const (
	fixtureRoot  = "../../../test/conformance"
	modelID      = "replay"
	prompt       = "Replay the provider stream."
	objectSchema = `{"type":"object"}`
)

var clientFunctionName = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

type golden struct {
	parts    []provider.StreamPart
	raw      []json.RawMessage
	history  []provider.StreamPart
	builtins map[string]struct{}
	fixture  string
	setup    func(context.Context, provider.CallOptions) (*provider.StreamResult, error)
}

func readGoldens(t *testing.T, path string) []golden {
	t.Helper()
	f, err := os.Open(path)
	require.NoError(t, err)
	defer func() { _ = f.Close() }()
	var config struct {
		ProviderTools map[string]struct{} `yaml:"providerTools"`
	}
	data, err := os.ReadFile(filepath.Join(filepath.Dir(path), "config.yaml"))
	require.NoError(t, err)
	require.NoError(t, yaml.Unmarshal(data, &config))
	var goldens []golden
	var history []provider.StreamPart
	decoder := json.NewDecoder(f)
	for {
		var record struct {
			Parts []json.RawMessage `json:"parts"`
		}
		if err := decoder.Decode(&record); errors.Is(err, io.EOF) {
			return goldens
		} else {
			require.NoError(t, err)
		}
		require.NotEmpty(t, record.Parts, "each recorded model call has at least one part")
		g := golden{raw: record.Parts, parts: make([]provider.StreamPart, len(record.Parts)), builtins: config.ProviderTools, history: slices.Clone(history)}
		for i, part := range record.Parts {
			require.NoError(t, json.Unmarshal(part, &g.parts[i]), "part %d", i)
			if p := g.parts[i]; p.Type == provider.PartToolCall && p.ProviderExecuted {
				history = append(history, p)
			}
		}
		goldens = append(goldens, g)
	}
}

type replayModel struct {
	golden
	calls chan provider.CallOptions
}

func (*replayModel) SpecificationVersion() string               { return "v4" }
func (*replayModel) Provider() string                           { return "replay" }
func (*replayModel) ModelID() string                            { return modelID }
func (*replayModel) SupportedURLs() map[string][]*regexp.Regexp { return nil }
func (*replayModel) DoGenerate(context.Context, provider.CallOptions) (*provider.GenerateResult, error) {
	return nil, errors.New("unexpected unary call in stream replay")
}

func (m *replayModel) DoStream(ctx context.Context, options provider.CallOptions) (*provider.StreamResult, error) {
	select {
	case m.calls <- options:
	default:
		return nil, errors.New("unexpected repeated model invocation")
	}
	if m.setup != nil {
		return m.setup(ctx, options)
	}
	stream := make(chan provider.StreamPart, len(m.parts))
	for _, part := range m.parts {
		if part.Type != provider.PartRaw || options.IncludeRawChunks {
			stream <- part
		}
	}
	close(stream)
	return &provider.StreamResult{Stream: stream}, nil
}

type adapter struct {
	name  string
	new   func(*execution.Runtime) (http.Handler, error)
	check func(*testing.T, *httptest.Server, golden, <-chan provider.CallOptions)
}

var adapters = []adapter{
	{"chat", func(r *execution.Runtime) (http.Handler, error) { return chatcompletions.New(r) }, checkChat},
	{"messages", messages.New, checkMessages},
	{"responses", responses.New, checkResponses},
	{"providerwire", wire.New, checkProviderWire},
}

func replayAdapters(t *testing.T, g golden, apis []adapter) {
	t.Helper()
	for _, api := range apis {
		t.Run(api.name, func(t *testing.T) {
			m := &replayModel{golden: g, calls: make(chan provider.CallOptions, 2)}
			c, err := catalog.NewStatic([]catalog.StaticEntry{{Info: catalog.ModelInfo{ID: modelID}, Model: m}})
			require.NoError(t, err)
			runtime, err := execution.New(execution.Config{Selector: execution.CatalogSelector(c), Limits: execution.DefaultLimits})
			require.NoError(t, err)
			h, err := api.new(runtime)
			require.NoError(t, err)
			server := httptest.NewTLSServer(h)
			defer server.Close()
			server.Client().Timeout = 5 * time.Second
			api.check(t, server, g, m.calls)
			if api.name != "providerwire" {
				options := invokedOptions(t, m.calls)
				assert.False(t, options.IncludeRawChunks)
			}
			assert.Empty(t, m.calls, "replay must invoke the model exactly once")
		})
	}
}

func invokedOptions(t *testing.T, calls <-chan provider.CallOptions) provider.CallOptions {
	t.Helper()
	select {
	case options := <-calls:
		return options
	default:
		t.Fatal("client did not invoke the model")
		return provider.CallOptions{}
	}
}

func TestAdapterMapping_Goldens(t *testing.T) {
	paths, err := filepath.Glob(filepath.Join(fixtureRoot, "*", "*", "*", "expected-provider-parts.jsonl"))
	require.NoError(t, err)
	require.GreaterOrEqual(t, len(paths), 154, "provider golden corpus must be available in the source checkout")
	for _, path := range paths {
		name, err := filepath.Rel(fixtureRoot, filepath.Dir(path))
		require.NoError(t, err)
		t.Run(name, func(t *testing.T) {
			goldens := readGoldens(t, path)
			if len(goldens) == 0 {
				checkSetupGolden(t, name, filepath.Dir(path))
				return
			}
			for i, g := range goldens {
				call := fmt.Sprintf("call-%d", i+1)
				g.fixture = filepath.ToSlash(name) + "/" + call
				t.Run(call, func(t *testing.T) { replayAdapters(t, g, adapters) })
			}
		})
	}
}

func (g golden) toolNames() []string {
	var names []string
	for _, part := range g.parts {
		if (part.Type == provider.PartToolCall || part.Type == provider.PartToolInputStart) && g.isClientFunction(part) && !slices.Contains(names, part.ToolName) {
			names = append(names, part.ToolName)
		}
	}
	return names
}

func (g golden) isClientFunction(part provider.StreamPart) bool {
	_, builtin := g.builtins[part.ToolName]
	return !builtin && !part.ProviderExecuted && !isTrue(part.Dynamic) && part.InputEncoding != provider.ToolInputEncodingText && clientFunctionName.MatchString(part.ToolName)
}

func isTrue(v *bool) bool { return v != nil && *v }

func count(v *int) int64 {
	if v == nil {
		return 0
	}
	return int64(*v)
}

func nativeRequest(t *testing.T, g golden, fields map[string]any, function func(string) any) []byte {
	t.Helper()
	fields["model"] = modelID
	var tools []any
	for _, name := range g.toolNames() {
		tools = append(tools, function(name))
	}
	if len(tools) != 0 {
		fields["tools"] = tools
	}
	body, err := json.Marshal(fields)
	require.NoError(t, err)
	return body
}

type wireCapture struct {
	http.RoundTripper
	status int
	body   []byte
}

func (c *wireCapture) RoundTrip(r *http.Request) (*http.Response, error) {
	res, err := c.RoundTripper.RoundTrip(r)
	if err != nil {
		return nil, err
	}
	c.status = res.StatusCode
	c.body, err = io.ReadAll(res.Body)
	_ = res.Body.Close()
	if err != nil {
		return nil, err
	}
	res.Body = io.NopCloser(bytes.NewReader(c.body))
	return res, nil
}

func captureClient(server *httptest.Server) (*http.Client, *wireCapture) {
	client := *server.Client()
	capture := &wireCapture{RoundTripper: client.Transport}
	client.Transport = capture
	return &client, capture
}

func sseData(t *testing.T, body []byte) []string {
	t.Helper()
	body = bytes.ReplaceAll(body, []byte("\r\n"), []byte("\n"))
	require.True(t, bytes.HasSuffix(body, []byte("\n\n")), "stream must end on a complete SSE event")
	var frames []string
	for _, frame := range bytes.Split(bytes.TrimSuffix(body, []byte("\n\n")), []byte("\n\n")) {
		if bytes.HasPrefix(frame, []byte("event: ")) {
			_, frame, _ = bytes.Cut(frame, []byte("\n"))
		}
		data, ok := bytes.CutPrefix(frame, []byte("data: "))
		require.True(t, ok && !bytes.ContainsRune(data, '\n'), "want one data line per SSE event")
		frames = append(frames, string(data))
	}
	return frames
}

func checkErrorFrame(t *testing.T, raw, code, kind string) string {
	t.Helper()
	var envelope struct {
		Type  string
		Error *struct{ Code, Type, Message string }
	}
	require.NoError(t, json.Unmarshal([]byte(raw), &envelope))
	require.NotNil(t, envelope.Error, "expected a safe error frame: %s", raw)
	if code != "" {
		assert.Equal(t, code, envelope.Error.Code)
	}
	if kind != "" {
		assert.Equal(t, "error", envelope.Type)
		assert.Equal(t, kind, envelope.Error.Type)
	}
	assert.NotEmpty(t, envelope.Error.Message)
	assert.NotContains(t, raw, privateErrorText)
	assert.NotContains(t, raw, privateErrorBody)
	return envelope.Error.Message
}

func checkSetupGolden(t *testing.T, name, dir string) {
	t.Helper()
	require.Equal(t, "openai/upstream/error", filepath.ToSlash(name), "unexpected empty provider-parts golden")
	data, err := os.ReadFile(filepath.Join(dir, "input.chunks.txt"))
	require.NoError(t, err)
	native := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for _, line := range bytes.Split(bytes.TrimSpace(data), []byte("\n")) {
			_, _ = fmt.Fprintf(w, "data: %s\n\n", line)
		}
	}))
	defer native.Close()
	model := openai.NewResponses("test", "gpt-4o-mini", openai.WithRequestOptions(option.WithBaseURL(native.URL+"/v1/"), option.WithHTTPClient(native.Client()), option.WithMaxRetries(0)))
	replayAdapters(t, golden{setup: model.DoStream}, adapters)
}
