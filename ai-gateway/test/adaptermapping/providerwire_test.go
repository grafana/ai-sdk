package adaptermapping

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"
	"time"

	wire "github.com/grafana/ai-sdk/ai-gateway/providerwire/v4"
	"github.com/grafana/ai-sdk/provider"
	"github.com/grafana/ai-sdk/schema"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var providerWireStreamSchema = sync.OnceValues(func() (*schema.CompiledSchema, error) {
	data, err := os.ReadFile("../../providerwire/v4/schema/stream_event.json")
	if err != nil {
		return nil, err
	}
	return schema.CompileSchema(data)
})

func checkProviderWire(t *testing.T, server *httptest.Server, g golden, calls <-chan provider.CallOptions) {
	t.Helper()
	options := provider.CallOptions{
		Prompt:           []provider.Message{provider.NewSystemMessage("Keep the response concise."), provider.UserText(prompt)},
		MaxOutputTokens:  new(1024),
		StopSequences:    []string{"<end>"},
		IncludeRawChunks: true,
	}
	for _, name := range g.toolNames() {
		options.Tools = append(options.Tools, provider.Tool{Type: provider.ToolTypeFunction, Name: name, InputSchema: json.RawMessage(objectSchema)})
	}
	for _, historical := range g.history {
		for _, part := range g.parts {
			if part.Type != provider.PartToolResult || part.ToolCallID != historical.ToolCallID {
				continue
			}
			call := provider.ToolCallPart(historical.ToolCallID, historical.ToolName, json.RawMessage(historical.Input))
			call.ProviderExecuted = true
			options.Prompt = append(options.Prompt, provider.NewAssistantMessage(call))
			break
		}
	}
	if len(options.Tools) != 0 {
		options.ToolChoice = &provider.ToolChoice{Type: provider.ToolChoiceAuto}
	}
	body, err := json.Marshal(options)
	require.NoError(t, err)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, server.URL+wire.LanguageModelPath, bytes.NewReader(body))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(wire.HeaderSpecificationVersion, wire.SpecificationVersion)
	req.Header.Set(wire.HeaderModelID, modelID)
	req.Header.Set(wire.HeaderStreaming, "true")
	res, err := server.Client().Do(req)
	require.NoError(t, err)
	defer func() { _ = res.Body.Close() }()
	data, err := io.ReadAll(res.Body)
	require.NoError(t, err)
	if g.setup != nil {
		assert.Equal(t, rateLimited.http, res.StatusCode)
		checkErrorFrame(t, string(data), rateLimited.wire, "")
	} else {
		require.Equal(t, http.StatusOK, res.StatusCode)
		assert.Contains(t, res.Header.Get("Content-Type"), "text/event-stream")
		checkProviderWireFrames(t, g, sseData(t, data))
	}
	got, err := json.Marshal(invokedOptions(t, calls))
	require.NoError(t, err)
	assert.JSONEq(t, string(body), string(got), "ProviderWire request fields at the model boundary")
}

func checkProviderWireFrames(t *testing.T, g golden, frames []string) {
	t.Helper()
	schema, err := providerWireStreamSchema()
	require.NoError(t, err)
	assert.Equal(t, len(g.parts), len(frames), "every part must be forwarded once")
	for i := 0; i < min(len(frames), len(g.parts)); i++ {
		got := json.RawMessage(frames[i])
		require.NoError(t, schema.Validate(got), "ProviderWire frame %d", i)
		want := jsonObject(t, g.raw[i])
		actual := jsonObject(t, got)
		part := g.parts[i]
		require.Equal(t, string(part.Type), actual["type"], "part %d: %s", i, got)
		switch part.Type {
		case provider.PartError:
			checkErrorFrame(t, frames[i], streamFailure(part).wire, "")
			continue
		case provider.PartResponseMeta:
			if stamp, ok := want["timestamp"].(string); ok {
				instant, err := time.Parse(time.RFC3339Nano, stamp)
				require.NoError(t, err)
				want["timestamp"] = instant.UTC().Format(time.RFC3339Nano)
			}
		case provider.PartToolResult:
			if want["isError"] == false {
				delete(want, "isError")
			}
		}
		assert.Equal(t, want, actual, "ProviderWire frame %d (%s)", i, part.Type)
	}
}

func jsonObject(t *testing.T, raw json.RawMessage) map[string]any {
	t.Helper()
	var object map[string]any
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	require.NoError(t, d.Decode(&object))
	return object
}
