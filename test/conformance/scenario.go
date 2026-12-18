//go:build conformance

package conformance

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	aisdk "github.com/grafana/ai-sdk"
	"github.com/grafana/ai-sdk/provider"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

type outputFailure string

const (
	outputSchemaValidation outputFailure = "schema-validation"
	outputOtherFailure     outputFailure = "other"
)

type ScenarioResult struct {
	Chunks   []map[string]any `json:"chunks"`
	Usage    []provider.Usage `json:"usage"`
	Object   any              `json:"object"`
	Generate any              `json:"generate,omitempty"`
	Error    string           `json:"error,omitempty"`
	// ProviderParts holds the normalized stream parts of each model call when
	// the fixture provider has a provider-parts golden.
	ProviderParts []providerPartsCall `json:"providerParts,omitempty"`
	OutputFailure outputFailure       `json:"outputFailure,omitempty"`

	outputErr error
}

func ExecuteScenario(ctx context.Context, cfg *Config, providerName string, model provider.LanguageModel) (ScenarioResult, error) {
	capture := ScenarioResult{Chunks: []map[string]any{}, Usage: []provider.Usage{}}
	tools, err := cfg.BuildToolSet()
	if err != nil {
		return capture, fmt.Errorf("building tools: %w", err)
	}
	providerOpts, err := cfg.BuildProviderOptions()
	if err != nil {
		return capture, err
	}
	responseFormat, err := cfg.BuildResponseFormat()
	if err != nil {
		return capture, err
	}
	prompt := cfg.Prompt
	if prompt == "" {
		prompt = "test"
	}
	var messages []provider.Message
	if len(cfg.UIMessages) > 0 {
		uiMessages, buildErr := cfg.BuildUIMessages()
		if buildErr != nil {
			return capture, buildErr
		}
		messages, err = aisdk.ConvertToModelMessages(uiMessages, aisdk.WithTools(tools))
	} else {
		messages, err = cfg.BuildMessages(prompt)
	}
	if err != nil {
		return capture, err
	}
	if cfg.Operation == OperationGenerate {
		if cfg.System != "" {
			messages = append([]provider.Message{provider.NewSystemMessage(cfg.System)}, messages...)
		}
		result, callErr := model.DoGenerate(ctx, provider.CallOptions{
			Prompt: messages, ResponseFormat: responseFormat, Headers: cfg.Headers,
			ProviderOptions: provider.BuildProviderOptions(providerOpts...),
		})
		if callErr != nil {
			capture.Error = callErr.Error()
			return capture, nil
		}
		capture.Generate = generateResultSnapshot{
			StructuredOutputText: result.StructuredOutputText,
			Content:              result.Content, FinishReason: result.FinishReason, Usage: result.Usage,
			ProviderMetadata: result.ProviderMetadata, Warnings: result.Warnings,
		}
		return capture, nil
	}
	out, err := cfg.BuildOutput()
	if err != nil {
		return capture, err
	}
	opts := cfg.buildStreamOptions(messages, tools, providerOpts, []aisdk.StopCondition{aisdk.StepCountIs(cfg.StopWhenStepCount)}, out, responseFormat)
	if cfg.MaxRetries != nil {
		opts = append(opts, aisdk.WithMaxRetries(*cfg.MaxRetries))
	}
	var recorder *recordingModel
	if providerPartsProviders[providerName] {
		recorder = newRecordingModel(model)
		model = recorder
	}
	result := aisdk.StreamText(ctx, model, opts...)
	for chunk := range result.ToUIMessageStream(cfg.BuildUIMessageStreamOptions()...) {
		data, err := json.Marshal(chunk)
		if err != nil {
			return capture, err
		}
		var parsed map[string]any
		if err := json.Unmarshal(data, &parsed); err != nil {
			return capture, err
		}
		capture.Chunks = append(capture.Chunks, parsed)
	}
	for _, step := range result.Steps() {
		capture.Usage = append(capture.Usage, step.Usage)
	}
	capture.Object = result.OutputValue()
	capture.outputErr = result.OutputError()
	if capture.outputErr != nil {
		var validationErr *jsonschema.ValidationError
		capture.OutputFailure = outputOtherFailure
		if errors.As(capture.outputErr, &validationErr) {
			capture.OutputFailure = outputSchemaValidation
		}
	}
	if err := result.Err(); err != nil {
		capture.Error = err.Error()
	}
	if recorder != nil {
		capture.ProviderParts, err = normalizeProviderCalls(providerName, recorder.recordedCalls())
		if err != nil {
			return capture, err
		}
	}
	return capture, nil
}
