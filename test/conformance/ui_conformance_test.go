package conformance

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/grafana/ai-sdk"
	"github.com/grafana/ai-sdk/output"
	"github.com/grafana/ai-sdk/provider"
	"github.com/grafana/ai-sdk/schema"
	"github.com/stretchr/testify/require"
)

type uiFixtureModel struct {
	parts   []provider.StreamPart
	request *provider.CallOptions
	// steps, when set, replaces parts with one input per model call.
	steps [][]provider.StreamPart
	calls *int
}

func (m uiFixtureModel) SpecificationVersion() string { return "v4" }
func (m uiFixtureModel) Provider() string             { return "test" }
func (m uiFixtureModel) ModelID() string              { return "test-model" }
func (m uiFixtureModel) SupportedURLs() map[string][]*regexp.Regexp {
	return nil
}
func (m uiFixtureModel) DoStream(_ context.Context, opts provider.CallOptions) (*provider.StreamResult, error) {
	if m.request != nil {
		*m.request = opts
	}
	parts := m.parts
	if m.steps != nil {
		parts = m.steps[*m.calls]
		*m.calls++
	}
	stream := make(chan provider.StreamPart, len(parts))
	for _, part := range parts {
		stream <- part
	}
	close(stream)
	return &provider.StreamResult{Stream: stream}, nil
}
func (m uiFixtureModel) DoGenerate(context.Context, provider.CallOptions) (*provider.GenerateResult, error) {
	return nil, errors.New("ui fixture model does not support generate")
}

func TestUIConformance_Sources(t *testing.T) {
	fixtureDir := filepath.Join("ui", "sources")
	parts := loadUIFixtureParts(t, filepath.Join(fixtureDir, "input.jsonl"))
	expected := loadUIExpected(t, filepath.Join(fixtureDir, "expected.jsonl"))
	result := aisdk.StreamText(context.Background(), uiFixtureModel{parts: parts}, aisdk.WithModelMessages(provider.UserText("test")))
	var actual []map[string]any
	for chunk := range result.ToUIMessageStream(aisdk.WithUIMessageStreamSources(true), aisdk.WithUIMessageStreamGenerateID(func() string { return "message-1" })) {
		data, err := json.Marshal(chunk)
		require.NoError(t, err)
		var decoded map[string]any
		require.NoError(t, json.Unmarshal(data, &decoded))
		actual = append(actual, decoded)
	}
	require.NoError(t, result.Err())
	require.Equal(t, expected, actual)
}

func TestUIConformance_LocalToolPreliminary(t *testing.T) {
	fixtureDir := filepath.Join("ui", "local-tool-preliminary")
	parts := loadUIFixtureParts(t, filepath.Join(fixtureDir, "input.jsonl"))
	expected := loadUIExpected(t, filepath.Join(fixtureDir, "expected.jsonl"))
	result := aisdk.StreamText(t.Context(), uiFixtureModel{parts: parts},
		aisdk.WithModelMessages(provider.UserText("test")),
		aisdk.WithTools(aisdk.ToolSet{"lookup": {ExecuteStream: func(_ context.Context, _ json.RawMessage, _ aisdk.ToolExecutionOptions, emit func(json.RawMessage) error) error {
			if err := emit(json.RawMessage(`{"stage":"loading"}`)); err != nil {
				return err
			}
			return emit(json.RawMessage(`{"stage":"done"}`))
		}}}),
	)
	var actual []map[string]any
	for chunk := range result.ToUIMessageStream(aisdk.WithUIMessageStreamGenerateID(func() string { return "message-1" })) {
		data, err := json.Marshal(chunk)
		require.NoError(t, err)
		var decoded map[string]any
		require.NoError(t, json.Unmarshal(data, &decoded))
		actual = append(actual, decoded)
	}
	require.NoError(t, result.Err())
	require.Equal(t, expected, actual)
}

func TestUIConformance_ReasoningFiles(t *testing.T) {
	fixtureDir := filepath.Join("ui", "generated-files", "data-and-url")
	parts := loadUIFixtureParts(t, filepath.Join(fixtureDir, "input.jsonl"))
	expected := loadUIExpected(t, filepath.Join(fixtureDir, "expected.jsonl"))

	result := aisdk.StreamText(context.Background(), uiFixtureModel{parts: parts},
		aisdk.WithModelMessages(provider.UserText("test")),
	)
	var actual []map[string]any
	for chunk := range result.ToUIMessageStream(
		aisdk.WithUIMessageStreamGenerateID(func() string { return "message-1" }),
	) {
		data, err := json.Marshal(chunk)
		require.NoError(t, err)
		var decoded map[string]any
		require.NoError(t, json.Unmarshal(data, &decoded))
		actual = append(actual, decoded)
	}

	require.Equal(t, expected, actual)
}

func TestUIConformance_InvalidProviderToolInput(t *testing.T) {
	fixtureDir := filepath.Join("ui", "invalid-provider-tool-input")
	parts := loadUIFixtureParts(t, filepath.Join(fixtureDir, "input.jsonl"))
	expected := loadUIExpected(t, filepath.Join(fixtureDir, "expected.jsonl"))
	inputSchema, err := schema.SchemaFromJSON(json.RawMessage(`{"type":"object","properties":{"query":{"type":"string"}},"required":["query"]}`))
	require.NoError(t, err)

	result := aisdk.StreamText(context.Background(), uiFixtureModel{parts: parts},
		aisdk.WithModelMessages(provider.UserText("test")),
		aisdk.WithTools(aisdk.ToolSet{
			"web_search": {InputSchema: inputSchema},
		}),
	)
	var actual []map[string]any
	for chunk := range result.ToUIMessageStream(
		aisdk.WithUIMessageStreamGenerateID(func() string { return "message-1" }),
	) {
		data, err := json.Marshal(chunk)
		require.NoError(t, err)
		var decoded map[string]any
		require.NoError(t, json.Unmarshal(data, &decoded))
		actual = append(actual, decoded)
	}

	require.Equal(t, expected, actual)
}

func TestUIConformance_TextMetadataOnlyDelta(t *testing.T) {
	fixtureDir := filepath.Join("ui", "text-metadata-only-delta")
	parts := loadUIFixtureParts(t, filepath.Join(fixtureDir, "input.jsonl"))
	expected := loadUIExpected(t, filepath.Join(fixtureDir, "expected.jsonl"))

	result := aisdk.StreamText(context.Background(), uiFixtureModel{parts: parts},
		aisdk.WithModelMessages(provider.UserText("test")),
		aisdk.WithOutput(output.JSON()),
	)
	var actual []map[string]any
	for chunk := range result.ToUIMessageStream(
		aisdk.WithUIMessageStreamGenerateID(func() string { return "message-1" }),
	) {
		data, err := json.Marshal(chunk)
		require.NoError(t, err)
		var decoded map[string]any
		require.NoError(t, json.Unmarshal(data, &decoded))
		actual = append(actual, decoded)
	}

	require.Equal(t, expected, actual)
}

func TestUIConformance_ErrorThenFinish(t *testing.T) {
	fixtureDir := filepath.Join("ui", "error-then-finish")
	parts := loadUIFixtureParts(t, filepath.Join(fixtureDir, "input.jsonl"))
	expected := loadUIExpected(t, filepath.Join(fixtureDir, "expected.jsonl"))

	result := aisdk.StreamText(t.Context(), uiFixtureModel{parts: parts},
		aisdk.WithModelMessages(provider.UserText("test")),
	)
	var actual []map[string]any
	for chunk := range result.ToUIMessageStream(
		aisdk.WithUIMessageStreamGenerateID(func() string { return "message-1" }),
		aisdk.OnUIMessageStreamError(func(error) string { return "provider error" }),
	) {
		data, err := json.Marshal(chunk)
		require.NoError(t, err)
		var decoded map[string]any
		require.NoError(t, json.Unmarshal(data, &decoded))
		actual = append(actual, decoded)
	}

	require.Equal(t, expected, actual)
}

func TestUIConformance_FinishThenError(t *testing.T) {
	for _, name := range []string{"terminal", "next-segment"} {
		t.Run(name, func(t *testing.T) {
			fixtureDir := filepath.Join("ui", "finish-then-error", name)
			parts := loadUIFixtureParts(t, filepath.Join(fixtureDir, "input.jsonl"))
			expected := loadUIExpected(t, filepath.Join(fixtureDir, "expected.jsonl"))

			result := aisdk.StreamText(t.Context(), uiFixtureModel{parts: parts},
				aisdk.WithModelMessages(provider.UserText("test")),
			)
			var actual []map[string]any
			for chunk := range result.ToUIMessageStream(
				aisdk.WithUIMessageStreamGenerateID(func() string { return "message-1" }),
				aisdk.OnUIMessageStreamError(func(error) string { return "provider error" }),
			) {
				data, err := json.Marshal(chunk)
				require.NoError(t, err)
				var decoded map[string]any
				require.NoError(t, json.Unmarshal(data, &decoded))
				actual = append(actual, decoded)
			}

			require.Equal(t, expected, actual)
		})
	}
}

func TestUIConformance_EffectiveToolChoice(t *testing.T) {
	for _, tc := range []struct {
		name   string
		choice provider.ToolChoice
	}{
		{"required-no-call", provider.ToolChoice{Type: provider.ToolChoiceRequired}},
		{"named-miss", provider.ToolChoice{Type: provider.ToolChoiceTool, ToolName: "tool1"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixtureDir := filepath.Join("ui", "effective-tool-choice", tc.name)
			parts := loadUIFixtureParts(t, filepath.Join(fixtureDir, "input.jsonl"))
			expected := loadUIExpected(t, filepath.Join(fixtureDir, "expected.jsonl"))
			inputSchema, err := schema.SchemaFromJSON(json.RawMessage(`{"type":"object","properties":{"value":{"type":"string"}},"required":["value"]}`))
			require.NoError(t, err)
			executions := 0
			result := aisdk.StreamText(t.Context(), uiFixtureModel{parts: parts},
				aisdk.WithModelMessages(provider.UserText("test")),
				aisdk.WithToolChoice(tc.choice),
				aisdk.WithTools(aisdk.ToolSet{
					"tool1": {InputSchema: inputSchema},
					"tool2": {InputSchema: inputSchema, Execute: func(context.Context, json.RawMessage, aisdk.ToolExecutionOptions) (json.RawMessage, error) {
						executions++
						return nil, errors.New("unexpected tool execution")
					}},
				}),
			)
			var actual []map[string]any
			for chunk := range result.ToUIMessageStream(
				aisdk.WithUIMessageStreamGenerateID(func() string { return "message-1" }),
				aisdk.OnUIMessageStreamError(func(error) string { return "tool choice violated" }),
			) {
				data, err := json.Marshal(chunk)
				require.NoError(t, err)
				var decoded map[string]any
				require.NoError(t, json.Unmarshal(data, &decoded))
				actual = append(actual, decoded)
			}
			require.Equal(t, expected, actual)
			require.Error(t, result.Err())
			require.Zero(t, executions)
		})
	}
}

func TestUIConformance_ToolCallPreparation(t *testing.T) {
	fixtureDir := filepath.Join("ui", "tool-call-preparation")
	parts := loadUIFixtureParts(t, filepath.Join(fixtureDir, "input.jsonl"))
	expected := loadUIExpected(t, filepath.Join(fixtureDir, "expected.jsonl"))
	inputSchema, err := schema.SchemaFromJSON(json.RawMessage(`{"type":"object","properties":{"value":{"type":"string"}},"required":["value"]}`))
	require.NoError(t, err)
	result := aisdk.StreamText(t.Context(), uiFixtureModel{parts: parts},
		aisdk.WithModelMessages(provider.UserText("test")),
		aisdk.WithTools(aisdk.ToolSet{"lookup": {
			InputSchema: inputSchema,
			Execute: func(_ context.Context, input json.RawMessage, _ aisdk.ToolExecutionOptions) (json.RawMessage, error) {
				var parsed struct{ Value json.RawMessage }
				err := json.Unmarshal(input, &parsed)
				return parsed.Value, err
			},
		}}),
		aisdk.WithRepairToolCall(func(context.Context, aisdk.ToolCallRepairOptions) (*aisdk.ToolCallRepairResult, error) {
			return &aisdk.ToolCallRepairResult{Input: json.RawMessage(`{"value":" fixed "}`)}, nil
		}),
		aisdk.WithRefineToolInput(map[string]aisdk.RefineToolInputFunc{
			"lookup": func(_ context.Context, input json.RawMessage) (json.RawMessage, error) {
				var parsed struct {
					Value string `json:"value"`
				}
				if err := json.Unmarshal(input, &parsed); err != nil {
					return nil, err
				}
				parsed.Value = strings.TrimSpace(parsed.Value)
				return json.Marshal(parsed)
			},
		}),
	)
	var actual []map[string]any
	for chunk := range result.ToUIMessageStream(aisdk.WithUIMessageStreamGenerateID(func() string { return "message-1" })) {
		data, err := json.Marshal(chunk)
		require.NoError(t, err)
		var decoded map[string]any
		require.NoError(t, json.Unmarshal(data, &decoded))
		actual = append(actual, decoded)
	}
	require.NoError(t, result.Err())
	require.Equal(t, expected, actual)
}

func TestUIConformance_BoundedArrayOutput(t *testing.T) {
	for _, tc := range []struct {
		name string
		opts []output.ArrayOption
	}{
		{"within", []output.ArrayOption{output.WithMinItems(1), output.WithMaxItems(2)}},
		{"overflow", []output.ArrayOption{output.WithMaxItems(2)}},
		{"below-minimum", []output.ArrayOption{output.WithMinItems(2)}},
		{"multi-step-capped", []output.ArrayOption{output.WithMaxItems(2)}},
		{"multi-step-unbounded", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixtureDir := filepath.Join("ui", "bounded-array-output", tc.name)
			var request provider.CallOptions
			model := uiFixtureModel{request: &request}
			var opts []aisdk.StreamOption
			if _, err := os.Stat(filepath.Join(fixtureDir, "input-1.jsonl")); err == nil {
				model.calls = new(int)
				model.steps = [][]provider.StreamPart{
					loadUIFixtureParts(t, filepath.Join(fixtureDir, "input-1.jsonl")),
					loadUIFixtureParts(t, filepath.Join(fixtureDir, "input-2.jsonl")),
				}
				lookupSchema, err := schema.SchemaFromJSON(json.RawMessage(`{"type":"object"}`))
				require.NoError(t, err)
				opts = append(opts,
					aisdk.WithTools(aisdk.ToolSet{"lookup": {InputSchema: lookupSchema, Execute: func(context.Context, json.RawMessage, aisdk.ToolExecutionOptions) (json.RawMessage, error) {
						return json.RawMessage(`{}`), nil
					}}}),
					aisdk.WithStopWhen(aisdk.StepCountIs(3)),
				)
			} else {
				model.parts = loadUIFixtureParts(t, filepath.Join(fixtureDir, "input.jsonl"))
			}
			expectedChunks := loadUIExpected(t, filepath.Join(fixtureDir, "expected.jsonl"))
			data, err := os.ReadFile(filepath.Join(fixtureDir, "expected-output.json"))
			require.NoError(t, err)
			var expected struct {
				ResponseFormat     json.RawMessage   `json:"responseFormat"`
				Elements           []json.RawMessage `json:"elements"`
				ElementStreamError *string           `json:"elementStreamError"`
				OutputError        *string           `json:"outputError"`
			}
			require.NoError(t, json.Unmarshal(data, &expected))

			elementSchema, err := schema.SchemaFromJSON(json.RawMessage(`{"type":"object","properties":{"name":{"type":"string"}},"required":["name"],"additionalProperties":false}`))
			require.NoError(t, err)
			out, err := output.Array[any](elementSchema, tc.opts...)
			require.NoError(t, err)
			opts = append(opts, aisdk.WithModelMessages(provider.UserText("test")), aisdk.WithOutput(out))
			result := aisdk.StreamText(t.Context(), model, opts...)
			var elements []json.RawMessage
			elementsDone := make(chan struct{})
			go func() {
				defer close(elementsDone)
				for element := range result.ElementStream() {
					elements = append(elements, element)
				}
			}()
			var actualChunks []map[string]any
			for chunk := range result.ToUIMessageStream(aisdk.WithUIMessageStreamGenerateID(func() string { return "message-1" })) {
				data, err := json.Marshal(chunk)
				require.NoError(t, err)
				var decoded map[string]any
				require.NoError(t, json.Unmarshal(data, &decoded))
				actualChunks = append(actualChunks, decoded)
			}
			<-elementsDone

			require.Equal(t, expectedChunks, actualChunks)
			requestFormat, err := json.Marshal(request.ResponseFormat)
			require.NoError(t, err)
			require.JSONEq(t, string(expected.ResponseFormat), string(requestFormat))
			require.Len(t, elements, len(expected.Elements))
			for i := range elements {
				require.JSONEq(t, string(expected.Elements[i]), string(elements[i]))
			}
			requireErrorCause(t, expected.ElementStreamError, result.ElementStreamError())
			requireErrorCause(t, expected.OutputError, result.OutputError())
		})
	}
}

func TestUIConformance_PartialOutput(t *testing.T) {
	nameSchema, err := schema.SchemaFromJSON(json.RawMessage(`{"type":"object","properties":{"name":{"type":"string"}},"required":["name"],"additionalProperties":false}`))
	require.NoError(t, err)
	array, err := output.Array[any](nameSchema)
	require.NoError(t, err)
	object, err := output.Object[any](nameSchema)
	require.NoError(t, err)
	seriesSchema, err := schema.SchemaFromJSON(json.RawMessage(`{"type":"object","properties":{"series":{"type":"string"},"values":{"type":"array","items":{"type":"number"}}},"required":["series","values"],"additionalProperties":false}`))
	require.NoError(t, err)
	series, err := output.Object[any](seriesSchema)
	require.NoError(t, err)
	for _, tc := range []struct {
		name string
		out  aisdk.Output
	}{
		{"empty-array", array},
		{"initial-array-minus", series},
		{"split-array-minus", series},
		{"multi-step-repeat", object},
		{"interleaved-text", object},
		{"first-text-start", object},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixtureDir := filepath.Join("ui", "partial-output", tc.name)
			model := uiFixtureModel{}
			opts := []aisdk.StreamOption{aisdk.WithModelMessages(provider.UserText("test")), aisdk.WithOutput(tc.out)}
			if _, err := os.Stat(filepath.Join(fixtureDir, "input-1.jsonl")); err == nil {
				model.calls = new(int)
				model.steps = [][]provider.StreamPart{
					loadUIFixtureParts(t, filepath.Join(fixtureDir, "input-1.jsonl")),
					loadUIFixtureParts(t, filepath.Join(fixtureDir, "input-2.jsonl")),
				}
				lookupSchema, err := schema.SchemaFromJSON(json.RawMessage(`{"type":"object"}`))
				require.NoError(t, err)
				opts = append(opts,
					aisdk.WithTools(aisdk.ToolSet{"lookup": {InputSchema: lookupSchema, Execute: func(context.Context, json.RawMessage, aisdk.ToolExecutionOptions) (json.RawMessage, error) {
						return json.RawMessage(`{}`), nil
					}}}),
					aisdk.WithStopWhen(aisdk.StepCountIs(3)),
				)
			} else {
				model.parts = loadUIFixtureParts(t, filepath.Join(fixtureDir, "input.jsonl"))
			}
			expectedChunks := loadUIExpected(t, filepath.Join(fixtureDir, "expected.jsonl"))
			data, err := os.ReadFile(filepath.Join(fixtureDir, "expected-partials.json"))
			require.NoError(t, err)
			var expectedPartials []json.RawMessage
			require.NoError(t, json.Unmarshal(data, &expectedPartials))
			data, err = os.ReadFile(filepath.Join(fixtureDir, "expected-result.json"))
			require.NoError(t, err)
			var expectedResult struct {
				Text        string          `json:"text"`
				Output      json.RawMessage `json:"output"`
				OutputError *string         `json:"outputError"`
			}
			require.NoError(t, json.Unmarshal(data, &expectedResult))

			result := aisdk.StreamText(t.Context(), model, opts...)
			var partials []json.RawMessage
			partialsDone := make(chan struct{})
			go func() {
				defer close(partialsDone)
				for partial := range result.PartialOutputStream() {
					partials = append(partials, partial)
				}
			}()
			var actualChunks []map[string]any
			for chunk := range result.ToUIMessageStream(aisdk.WithUIMessageStreamGenerateID(func() string { return "message-1" })) {
				data, err := json.Marshal(chunk)
				require.NoError(t, err)
				var decoded map[string]any
				require.NoError(t, json.Unmarshal(data, &decoded))
				actualChunks = append(actualChunks, decoded)
			}
			<-partialsDone

			require.Equal(t, expectedChunks, actualChunks)
			require.Len(t, partials, len(expectedPartials))
			for i := range partials {
				require.JSONEq(t, string(expectedPartials[i]), string(partials[i]))
			}
			require.Equal(t, expectedResult.Text, result.Text())
			// The upstream cause is a JavaScript JSON.parse message, so only
			// whether the final output failed is compared.
			if expectedResult.OutputError != nil {
				require.Error(t, result.OutputError())
				require.Nil(t, result.OutputValue())
			} else {
				require.NoError(t, result.OutputError())
				value, err := json.Marshal(result.OutputValue())
				require.NoError(t, err)
				require.JSONEq(t, string(expectedResult.Output), string(value))
			}
		})
	}
}

// requireErrorCause compares a Go error with the innermost upstream
// TypeValidationError cause, since the wrapping messages differ by runtime.
func requireErrorCause(t *testing.T, cause *string, err error) {
	t.Helper()
	if cause == nil {
		require.NoError(t, err)
		return
	}
	require.Error(t, err)
	require.True(t, strings.HasSuffix(err.Error(), ": "+*cause), "error %q does not end with upstream cause %q", err, *cause)
}

func loadUIExpected(t *testing.T, path string) []map[string]any {
	t.Helper()
	file, err := os.Open(path)
	require.NoError(t, err)
	defer func() { require.NoError(t, file.Close()) }()

	var chunks []map[string]any
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		var chunk map[string]any
		require.NoError(t, json.Unmarshal(scanner.Bytes(), &chunk))
		chunks = append(chunks, chunk)
	}
	require.NoError(t, scanner.Err())
	return chunks
}

func loadUIFixtureParts(t *testing.T, path string) []provider.StreamPart {
	t.Helper()
	file, err := os.Open(path)
	require.NoError(t, err)
	defer func() { require.NoError(t, file.Close()) }()

	var parts []provider.StreamPart
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		var part provider.StreamPart
		require.NoError(t, json.Unmarshal(scanner.Bytes(), &part))
		parts = append(parts, part)
	}
	require.NoError(t, scanner.Err())
	return parts
}

func TestUIConformance_ToolApprovalRequestReason(t *testing.T) {
	fixtureDir := filepath.Join("ui", "tool-approval-request-reason")
	parts := loadUIFixtureParts(t, filepath.Join(fixtureDir, "input.jsonl"))
	expected := loadUIExpected(t, filepath.Join(fixtureDir, "expected.jsonl"))
	result := aisdk.StreamText(t.Context(), uiFixtureModel{parts: parts},
		aisdk.WithModelMessages(provider.UserText("transfer")),
		aisdk.WithTools(aisdk.ToolSet{"transfer": {}}),
		aisdk.WithGenerateID(func() string { return "approval-1" }),
		aisdk.WithToolApproval(aisdk.ToolApprovalMap{"transfer": aisdk.ApprovalPolicy(aisdk.ToolApprovalUserApproval, "over budget")}),
	)
	var actual []map[string]any
	for chunk := range result.ToUIMessageStream(aisdk.WithUIMessageStreamGenerateID(func() string { return "message-1" })) {
		data, err := json.Marshal(chunk)
		require.NoError(t, err)
		var decoded map[string]any
		require.NoError(t, json.Unmarshal(data, &decoded))
		actual = append(actual, decoded)
	}
	require.NoError(t, result.Err())
	require.Equal(t, expected, actual)
}
