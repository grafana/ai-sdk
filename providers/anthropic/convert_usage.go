package anthropic

import (
	"encoding/json"
	"fmt"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/grafana/ai-sdk/provider"
)

type anthropicIterationType string

const (
	anthropicIterationCompaction      anthropicIterationType = "compaction"
	anthropicIterationMessage         anthropicIterationType = "message"
	anthropicIterationFallbackMessage anthropicIterationType = "fallback_message"
)

type anthropicUsage struct {
	inputTokens              int64
	outputTokens             int64
	cacheCreationInputTokens int64
	cacheReadInputTokens     int64
	reasoningTokens          *int64
	iterations               anthropic.BetaIterationsUsage
	iterationsRaw            json.RawMessage
	raw                      json.RawMessage
}

func (a *streamAdapter) resetUsage(usage anthropic.BetaUsage) error {
	a.usage = anthropicUsage{
		inputTokens:              usage.InputTokens,
		outputTokens:             a.usage.outputTokens,
		cacheCreationInputTokens: usage.CacheCreationInputTokens,
		cacheReadInputTokens:     usage.CacheReadInputTokens,
		reasoningTokens:          a.usage.reasoningTokens,
		iterations:               a.usage.iterations,
		iterationsRaw:            a.usage.iterationsRaw,
	}
	return a.mergeRawUsage(usage.RawJSON())
}

func (a *streamAdapter) updateUsage(usage anthropic.BetaMessageDeltaUsage) error {
	if usage.JSON.InputTokens.Valid() {
		a.usage.inputTokens = usage.InputTokens
	}
	a.usage.outputTokens = usage.OutputTokens
	if usage.JSON.OutputTokensDetails.Valid() {
		a.usage.reasoningTokens = thinkingTokenCount(usage.OutputTokensDetails)
	}
	if usage.JSON.CacheCreationInputTokens.Valid() {
		a.usage.cacheCreationInputTokens = usage.CacheCreationInputTokens
	}
	if usage.JSON.CacheReadInputTokens.Valid() {
		a.usage.cacheReadInputTokens = usage.CacheReadInputTokens
	}
	if usage.JSON.Iterations.Valid() {
		a.usage.iterations = usage.Iterations
	}
	if err := a.mergeRawUsage(usage.RawJSON()); err != nil {
		return err
	}
	if usage.JSON.Iterations.Valid() {
		a.usage.iterationsRaw = usageIterationsField(a.usage.raw)
	}
	return nil
}

func (a *streamAdapter) mergeRawUsage(raw string) error {
	merged := make(map[string]json.RawMessage)
	if len(a.usage.raw) > 0 {
		if err := json.Unmarshal(a.usage.raw, &merged); err != nil {
			return fmt.Errorf("unmarshaling accumulated usage: %w", err)
		}
	}
	if raw != "" {
		var update map[string]json.RawMessage
		if err := json.Unmarshal([]byte(raw), &update); err != nil {
			return fmt.Errorf("unmarshaling usage: %w", err)
		}
		for key, value := range update {
			merged[key] = value
		}
		if iterations, ok := merged["iterations"]; ok {
			filtered, err := filterUsageIterations(iterations)
			if err != nil {
				return err
			}
			merged["iterations"] = filtered
		}
	}
	if len(merged) == 0 {
		a.usage.raw = nil
		return nil
	}
	data, err := json.Marshal(merged)
	if err != nil {
		return fmt.Errorf("marshaling accumulated usage: %w", err)
	}
	a.usage.raw = data
	return nil
}

var usageIterationFields = map[string]struct{}{
	"type":                        {},
	"model":                       {},
	"input_tokens":                {},
	"output_tokens":               {},
	"cache_creation_input_tokens": {},
	"cache_read_input_tokens":     {},
}

// filterUsageIterations keeps the iteration fields upstream's response schema
// declares and drops the rest, such as the nested cache_creation breakdown.
func filterUsageIterations(raw json.RawMessage) (json.RawMessage, error) {
	var iterations []map[string]json.RawMessage
	if err := json.Unmarshal(raw, &iterations); err != nil {
		return raw, nil
	}
	for _, iteration := range iterations {
		for key := range iteration {
			if _, known := usageIterationFields[key]; !known {
				delete(iteration, key)
			}
		}
	}
	filtered, err := json.Marshal(iterations)
	if err != nil {
		return nil, fmt.Errorf("marshaling usage iterations: %w", err)
	}
	return filtered, nil
}

func projectUnaryUsage(raw json.RawMessage) (json.RawMessage, json.RawMessage, error) {
	var usage map[string]json.RawMessage
	if json.Unmarshal(raw, &usage) != nil || usage["iterations"] == nil {
		return raw, nil, nil
	}
	iterations, err := filterUsageIterations(usage["iterations"])
	if err != nil {
		return nil, nil, err
	}
	usage["iterations"] = iterations
	data, err := json.Marshal(usage)
	if err != nil {
		return nil, nil, fmt.Errorf("marshaling usage metadata: %w", err)
	}
	return data, iterations, nil
}

func convertAnthropicUsage(usage anthropicUsage) provider.Usage {
	inputTokens := usage.inputTokens
	outputTokens := usage.outputTokens
	cacheReadTokens := usage.cacheReadInputTokens
	cacheWriteTokens := usage.cacheCreationInputTokens
	servedByFallback := false
	for _, iteration := range usage.iterations {
		if anthropicIterationType(iteration.Type) == anthropicIterationFallbackMessage {
			servedByFallback = true
			break
		}
	}

	if len(usage.iterations) > 0 && !servedByFallback {
		var executorInputTokens int64
		var executorOutputTokens int64
		var executorCacheReadTokens int64
		var executorCacheWriteTokens int64
		executorIterations := 0
		for _, iteration := range usage.iterations {
			iterationType := anthropicIterationType(iteration.Type)
			if iterationType != anthropicIterationCompaction && iterationType != anthropicIterationMessage {
				continue
			}
			executorInputTokens += iteration.InputTokens
			executorOutputTokens += iteration.OutputTokens
			executorCacheReadTokens += iteration.CacheReadInputTokens
			executorCacheWriteTokens += iteration.CacheCreationInputTokens
			executorIterations++
		}
		if executorIterations > 0 {
			inputTokens = executorInputTokens
			outputTokens = executorOutputTokens
			cacheReadTokens = executorCacheReadTokens
			cacheWriteTokens = executorCacheWriteTokens
		}
	}

	noCache := int(inputTokens)
	cacheRead := int(cacheReadTokens)
	cacheWrite := int(cacheWriteTokens)
	totalInput := noCache + cacheRead + cacheWrite
	totalOutput := int(outputTokens)
	var textOutput, reasoningOutput *int
	if usage.reasoningTokens != nil {
		reasoning := int(*usage.reasoningTokens)
		text := totalOutput - reasoning
		reasoningOutput = &reasoning
		textOutput = &text
	}

	return provider.Usage{
		InputTokens: provider.InputTokenUsage{
			Total:      &totalInput,
			NoCache:    &noCache,
			CacheRead:  &cacheRead,
			CacheWrite: &cacheWrite,
		},
		OutputTokens: provider.OutputTokenUsage{Total: &totalOutput, Text: textOutput, Reasoning: reasoningOutput},
		Raw:          usage.raw,
	}
}

func thinkingTokenCount(details anthropic.BetaOutputTokensDetails) *int64 {
	if !details.JSON.ThinkingTokens.Valid() {
		return nil
	}
	return ptrInt64(details.ThinkingTokens)
}

func ptrInt64(value int64) *int64 { return &value }
