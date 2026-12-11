package aisdk

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/grafana/ai-sdk/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func legacyPromptMessages(items ...provider.ToolResultContentValue) []provider.Message {
	return []provider.Message{
		provider.NewAssistantMessage(provider.ContentPart{Type: provider.ContentPartTypeToolCall, ToolCallID: "previous", ToolName: "lookup", Input: json.RawMessage(`{}`)}),
		provider.NewToolMessage(provider.ToolResultPart("previous", "lookup", &provider.ToolResultOutput{Type: provider.ToolOutputContent, Content: items})),
	}
}

func TestPromptWarnings_GenerationAndStreaming(t *testing.T) {
	data := provider.Base64DataContent("dGVzdA==")
	url := provider.URLDataContent("https://example.com/report.pdf")
	reference := provider.ReferenceDataContent(json.RawMessage(`{"mock":"file-123"}`))
	filename := "report.pdf"
	for _, tc := range []struct {
		name    string
		item    provider.ToolResultContentValue
		message string
	}{
		{
			name:    "data",
			item:    provider.ToolResultContentValue{Type: provider.ToolContentFileData, Data: &data, MediaType: "application/pdf", Filename: &filename},
			message: `The "file-data" type for tool result content is deprecated. Use the "file" type with mediaType and { type: 'data', data } instead.`,
		},
		{
			name:    "url",
			item:    provider.ToolResultContentValue{Type: provider.ToolContentFileURL, Data: &url, MediaType: "application/pdf"},
			message: `The "file-url" type for tool result content is deprecated. Use the "file" type with mediaType and { type: 'url', url } instead.`,
		},
		{
			name:    "reference",
			item:    provider.ToolResultContentValue{Type: provider.ToolContentFileReference, Data: &reference, MediaType: "application"},
			message: `The "file-reference" type for tool result content is deprecated. Use the "file" type with mediaType and { type: 'reference', reference } instead.`,
		},
	} {
		for _, streaming := range []bool{false, true} {
			for _, providerStart := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/stream=%t/provider-start=%t", tc.name, streaming, providerStart), func(t *testing.T) {
					messages := legacyPromptMessages(tc.item)
					before, err := json.Marshal(messages)
					require.NoError(t, err)
					promptWarning := provider.Warning{Type: provider.WarnDeprecated, Setting: fmt.Sprintf(`"tool-result" content of type "%s"`, tc.item.Type), Message: tc.message}
					expected := []provider.Warning{promptWarning}
					providerWarning := provider.Warning{Type: provider.WarnUnsupported, Feature: "temperature"}
					if providerStart {
						expected = append(expected, providerWarning)
					}
					var received []provider.Message
					model := &mockModel{streamFunc: func(_ context.Context, opts provider.CallOptions) (*provider.StreamResult, error) {
						received = opts.Prompt
						ch := make(chan provider.StreamPart, 8)
						if providerStart {
							ch <- provider.StreamPart{Type: provider.PartStreamStart, Warnings: []provider.Warning{providerWarning}}
						}
						for part := range textStreamParts("ok") {
							ch <- part
						}
						close(ch)
						return &provider.StreamResult{Stream: ch}, nil
					}}
					var steps []StepResult
					var warnings []provider.Warning
					var callbackWarnings []provider.Warning
					callback := OnStepFinish(func(state OnStepFinishState) { callbackWarnings = state.Warnings })
					if streaming {
						result := StreamText(t.Context(), model, WithModelMessages(messages...), callback)
						var starts []StreamStartStep
						for part := range result.FullStream() {
							switch part := part.(type) {
							case StreamStartStep:
								starts = append(starts, part)
							case StreamTextStart:
								assert.Len(t, starts, 1)
							}
						}
						require.NoError(t, result.Err())
						require.Len(t, starts, 1)
						assert.Equal(t, expected, starts[0].Warnings)
						steps, warnings = result.Steps(), result.Warnings()
					} else {
						result, err := GenerateText(t.Context(), model, WithModelMessages(messages...), callback)
						require.NoError(t, err)
						steps, warnings = result.Steps, result.Warnings
					}
					require.Len(t, steps, 1)
					assert.Equal(t, expected, steps[0].Warnings)
					assert.Equal(t, expected, callbackWarnings)
					assert.Equal(t, expected, warnings)
					require.Len(t, received, 2)
					canonical := tc.item
					canonical.Type = provider.ToolContentFile
					assert.Equal(t, canonical, received[1].Content[0].Output.Content[0])
					assert.Equal(t, tc.item, messages[1].Content[0].Output.Content[0])
					after, err := json.Marshal(messages)
					require.NoError(t, err)
					assert.Equal(t, string(before), string(after))
					request, err := json.Marshal(received)
					require.NoError(t, err)
					assert.JSONEq(t, string(before), string(request))
				})
			}
		}
	}
}

func TestPromptWarnings_URLMediaType(t *testing.T) {
	for _, tc := range []struct{ url, mediaType, suffix string }{
		{"https://example.com/a.PNG?download=report.pdf#x", "image/png", "Inferred media type 'image/png' from URL."},
		{"https://example.com/report.pdf", "application/pdf", "Inferred media type 'application/pdf' from URL."},
		{"https://example.com/no-extension", "application/octet-stream", "Unable to infer media type from URL. Defaulting to 'application/octet-stream'."},
		{"https://example.com/file.constructor", "application/octet-stream", "Unable to infer media type from URL. Defaulting to 'application/octet-stream'."},
		{"https://example.com/file.txt", "application/octet-stream", "Unable to infer media type from URL. Defaulting to 'application/octet-stream'."},
	} {
		t.Run(tc.url, func(t *testing.T) {
			data := provider.URLDataContent(tc.url)
			messages := legacyPromptMessages(provider.ToolResultContentValue{Type: provider.ToolContentFileURL, Data: &data})
			var received []provider.Message
			model := &mockModel{streamFunc: func(_ context.Context, opts provider.CallOptions) (*provider.StreamResult, error) {
				received = opts.Prompt
				return &provider.StreamResult{Stream: textStreamParts("ok")}, nil
			}}
			result, err := GenerateText(t.Context(), model, WithModelMessages(messages...))
			require.NoError(t, err)
			require.Len(t, result.Warnings, 1)
			assert.Equal(t, provider.Warning{
				Type: provider.WarnDeprecated, Setting: `"tool-result" content of type "file-url"`,
				Message: `A "file-url" tool result content part is missing a "mediaType". ` + tc.suffix + ` The "file-url" type for tool result content is deprecated. Use the "file" type with mediaType and { type: 'url', url } instead.`,
			}, result.Warnings[0])
			assert.Equal(t, tc.mediaType, received[1].Content[0].Output.Content[0].MediaType)
			assert.Empty(t, messages[1].Content[0].Output.Content[0].MediaType)
			assert.Equal(t, provider.ToolContentFileURL, messages[1].Content[0].Output.Content[0].Type)
		})
	}
}

func TestPromptWarnings_RetriesAndSteps(t *testing.T) {
	data := provider.Base64DataContent("dGVzdA==")
	legacy := provider.ToolResultContentValue{Type: provider.ToolContentFileData, Data: &data, MediaType: "image/png"}
	for _, replacePrompt := range []bool{false, true} {
		t.Run(fmt.Sprintf("replace=%t", replacePrompt), func(t *testing.T) {
			messages := legacyPromptMessages(legacy, legacy)
			attempts := 0
			model := &mockModel{streamFunc: func(_ context.Context, opts provider.CallOptions) (*provider.StreamResult, error) {
				attempts++
				if attempts == 1 {
					return nil, &provider.APICallError{Message: "retry", IsRetryable: true, ResponseHeaders: map[string][]string{"Retry-After-Ms": {"0"}}}
				}
				if attempts == 2 {
					return &provider.StreamResult{Stream: toolCallStreamParts("again", `{}`)}, nil
				}
				return &provider.StreamResult{Stream: textStreamParts("ok")}, nil
			}}
			result := StreamText(t.Context(), model, WithModelMessages(messages...), WithMaxRetries(1),
				WithTools(ToolSet{"again": {InputSchema: testMustSchema(t, `{"type":"object"}`), Execute: func(context.Context, json.RawMessage, ToolExecutionOptions) (json.RawMessage, error) {
					return json.RawMessage(`"ok"`), nil
				}}}),
				WithStopWhen(StepCountIs(2)), WithPrepareStep(func(state PrepareStepState) (*PrepareStepResult, error) {
					if replacePrompt && state.StepNumber == 1 {
						return &PrepareStepResult{Messages: []provider.Message{provider.UserText("new")}}, nil
					}
					return nil, nil
				}))
			var starts []StreamStartStep
			for part := range result.FullStream() {
				switch part := part.(type) {
				case StreamStartStep:
					starts = append(starts, part)
				}
			}
			require.NoError(t, result.Err())
			assert.Equal(t, 3, attempts)
			steps := result.Steps()
			require.Len(t, steps, 2)
			require.Len(t, starts, 2)
			assert.Len(t, steps[0].Warnings, 2)
			assert.Equal(t, steps[0].Warnings, starts[0].Warnings)
			second := 2
			if replacePrompt {
				second = 0
			}
			assert.Len(t, steps[1].Warnings, second)
			assert.Equal(t, steps[1].Warnings, starts[1].Warnings)
			assert.Len(t, result.Warnings(), 2+second)
			assert.Equal(t, provider.ToolContentFileData, messages[1].Content[0].Output.Content[0].Type)
		})
	}
}

func TestPromptWarnings_PromptOrderAndCanonicalContent(t *testing.T) {
	data := provider.Base64DataContent("dGVzdA==")
	url := provider.URLDataContent("https://example.com/a.png")
	reference := provider.ReferenceDataContent(json.RawMessage(`{"mock":"file-1"}`))
	items := []provider.ToolResultContentValue{
		{Type: provider.ToolContentText, Text: "text"},
		{Type: provider.ToolContentFileURL, Data: &url, MediaType: "image/png"},
		{Type: provider.ToolContentFile, Data: &data, MediaType: "image/png"},
		{Type: provider.ToolContentCustom},
		{Type: provider.ToolContentFileData, Data: &data, MediaType: "image/png"},
	}
	assistant := provider.NewAssistantMessage(provider.ToolResultPart("hosted", "lookup", &provider.ToolResultOutput{Type: provider.ToolOutputContent, Content: items}))
	assistant.Content[0].ProviderExecuted = true
	messages := append([]provider.Message{assistant}, legacyPromptMessages(provider.ToolResultContentValue{Type: provider.ToolContentFileReference, Data: &reference, MediaType: "application"})...)
	model := &mockModel{streamFunc: func(context.Context, provider.CallOptions) (*provider.StreamResult, error) {
		return &provider.StreamResult{Stream: textStreamParts("ok")}, nil
	}}
	result, err := GenerateText(t.Context(), model, WithModelMessages(messages...))
	require.NoError(t, err)
	var settings []string
	for _, warning := range result.Warnings {
		settings = append(settings, warning.Setting)
	}
	assert.Equal(t, []string{
		`"tool-result" content of type "file-url"`,
		`"tool-result" content of type "file-data"`,
		`"tool-result" content of type "file-reference"`,
	}, settings)

	canonical := legacyPromptMessages(provider.ToolResultContentValue{Type: provider.ToolContentFile, Data: &data, MediaType: "image/png"})
	result, err = GenerateText(t.Context(), model, WithModelMessages(canonical...))
	require.NoError(t, err)
	assert.Empty(t, result.Warnings)
}

func TestPromptWarnings_GeneratedToolOutput(t *testing.T) {
	data := provider.Base64DataContent("dGVzdA==")
	output := &provider.ToolResultOutput{Type: provider.ToolOutputContent, Content: []provider.ToolResultContentValue{{Type: provider.ToolContentFileData, Data: &data, MediaType: "image/png"}}}
	calls := 0
	var secondPrompt []provider.Message
	model := &mockModel{streamFunc: func(_ context.Context, opts provider.CallOptions) (*provider.StreamResult, error) {
		calls++
		if calls == 1 {
			return &provider.StreamResult{Stream: toolCallStreamParts("lookup", `{}`)}, nil
		}
		secondPrompt = opts.Prompt
		return &provider.StreamResult{Stream: textStreamParts("ok")}, nil
	}}
	result, err := GenerateText(t.Context(), model, WithModelMessages(provider.UserText("lookup")), WithStopWhen(StepCountIs(2)),
		WithTools(ToolSet{"lookup": {
			InputSchema: testMustSchema(t, `{"type":"object"}`),
			Execute: func(context.Context, json.RawMessage, ToolExecutionOptions) (json.RawMessage, error) {
				return json.RawMessage(`null`), nil
			},
			ToModelOutput: func(ToolOutputContext) (*provider.ToolResultOutput, error) { return output, nil },
		}}))
	require.NoError(t, err)
	require.Len(t, result.Steps, 2)
	assert.Empty(t, result.Steps[0].Warnings)
	require.Len(t, result.Steps[1].Warnings, 1)
	assert.Equal(t, `"tool-result" content of type "file-data"`, result.Steps[1].Warnings[0].Setting)
	require.Len(t, secondPrompt, 3)
	assert.Equal(t, provider.ToolContentFile, secondPrompt[2].Content[0].Output.Content[0].Type)
	assert.Equal(t, provider.ToolContentFileData, output.Content[0].Type)
}
