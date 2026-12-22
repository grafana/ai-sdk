package aisdk

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/grafana/ai-sdk/provider"
)

// ToolCallRepairFunc attempts one repair. Returning nil without an error declines
// repair. The SDK stops waiting on cancellation; the callback must honor ctx
// to avoid running after the generation ends.
type ToolCallRepairFunc func(ctx context.Context, opts ToolCallRepairOptions) (*ToolCallRepairResult, error)

// ToolCallRepairOptions describes the failed call and effective step. Treat the
// tools and messages (including any system messages) as read-only.
type ToolCallRepairOptions struct {
	// ToolCall contains the original input bytes, which might not be valid JSON.
	ToolCall ToolCall
	Tools    ToolSet
	Messages []provider.Message
	Error    error
	Context  any
}

// ToolCallRepairResult replaces a tool call's arguments and optionally its name.
// An empty ToolName keeps the original name. Provider-executed calls can only
// repair arguments. Replacements for local calls must name model-visible tools.
type ToolCallRepairResult struct {
	ToolName string
	Input    json.RawMessage
}

// RefineToolInputFunc transforms a validated input before it is published or
// executed. Return valid JSON that still satisfies the tool's input constraints.
// For agent UI continuations, keep it valid against the registered tool schema
// even if the execution binding uses a different schema. The SDK stops waiting
// on cancellation; the callback must honor ctx to stop its own work.
type RefineToolInputFunc func(ctx context.Context, input json.RawMessage) (json.RawMessage, error)

func prepareToolCall(ctx context.Context, part provider.StreamPart, cfg *streamConfig, repairTools ToolSet, messages []provider.Message, stepContext any) (provider.StreamPart, json.RawMessage, error) {
	input, err := parseToolCallInput(part, cfg.tools)
	originalInput := input
	prepared := part
	if err != nil && repairTools != nil {
		var dynamic *bool
		if part.Dynamic != nil {
			dynamic = new(*part.Dynamic)
		}
		opts := ToolCallRepairOptions{
			ToolCall: ToolCall{
				ToolCallID:       part.ToolCallID,
				ToolName:         part.ToolName,
				Input:            json.RawMessage(part.Input),
				ProviderExecuted: part.ProviderExecuted,
				ProviderMetadata: cloneProviderMetadata(part.ProviderMetadata),
				Dynamic:          dynamic,
				Title:            part.Title,
			},
			Tools:    cloneToolSet(repairTools),
			Messages: cloneProviderMessages(messages),
			Error:    err,
			Context:  stepContext,
		}
		repair, repairErr := awaitToolPreparation(ctx, func() (*ToolCallRepairResult, error) {
			return cfg.repairToolCall(ctx, opts)
		})
		if repairErr != nil {
			return part, originalInput, fmt.Errorf("repairing tool call %q: %w", part.ToolCallID, repairErr)
		}
		if repair != nil && ctx.Err() == nil {
			if repair.ToolName != "" && repair.ToolName != part.ToolName {
				if part.ProviderExecuted {
					return part, originalInput, fmt.Errorf("repairing tool call %q: cannot rename a provider-executed tool", part.ToolCallID)
				}
				prepared.ToolName = repair.ToolName
				prepared.Title = repairTools[repair.ToolName].Title
			}
			if _, visible := repairTools[prepared.ToolName]; !part.ProviderExecuted && !visible {
				return part, originalInput, unavailableToolError(prepared.ToolName, repairTools)
			}
			prepared.Input = string(repair.Input)
			input, err = parseToolCallInput(prepared, cfg.tools)
		}
	}
	if err != nil {
		return part, originalInput, err
	}
	if refine := cfg.refineToolInput[prepared.ToolName]; refine != nil && ctx.Err() == nil {
		refineInput := bytes.Clone(input)
		refined, refineErr := awaitToolPreparation(ctx, func() (json.RawMessage, error) {
			return refine(ctx, refineInput)
		})
		if refineErr == nil && ctx.Err() == nil && !bytes.Equal(input, refined) {
			if !json.Valid(refined) {
				refineErr = errors.New("invalid JSON")
			} else {
				refineErr = validateParsedToolInput(prepared.ToolName, refined, cfg.tools[prepared.ToolName])
			}
		}
		if refineErr != nil {
			return part, originalInput, fmt.Errorf("refining input for tool %q: %w", prepared.ToolName, refineErr)
		}
		input = refined
	}
	return prepared, input, nil
}

func parseToolCallInput(part provider.StreamPart, tools ToolSet) (json.RawMessage, error) {
	tool, exists := tools[part.ToolName]
	unavailable := !exists && !part.ProviderExecuted
	input := json.RawMessage(part.Input)
	if !unavailable && strings.TrimSpace(part.Input) == "" {
		input = json.RawMessage(`{}`)
	}
	validJSON := json.Valid(input)
	if !validJSON {
		input, _ = json.Marshal(part.Input)
	}
	if unavailable {
		return input, unavailableToolError(part.ToolName, tools)
	}
	if !validJSON {
		return input, fmt.Errorf("invalid JSON input for tool %q", part.ToolName)
	}
	return input, validateParsedToolInput(part.ToolName, input, tool)
}

func unavailableToolError(name string, tools ToolSet) error {
	message := fmt.Sprintf("AI_NoSuchToolError: Model tried to call unavailable tool '%s'.", name)
	if tools == nil {
		return errors.New(message + " No tools are available.")
	}
	return errors.New(message + " Available tools: " + strings.Join(orderedToolNames(tools, nil), ", ") + ".")
}

func validateParsedToolInput(name string, input json.RawMessage, tool Tool) error {
	if tool.InputSchema.Compiled() != nil {
		if err := tool.InputSchema.Validate(input); err != nil {
			return fmt.Errorf("invalid input for tool %s: %w", name, err)
		}
	}
	if tool.ValidateInput != nil {
		if err := tool.ValidateInput(input); err != nil {
			return fmt.Errorf("invalid input for tool %s: %w", name, err)
		}
	}
	return nil
}

func awaitToolPreparation[T any](ctx context.Context, fn func() (T, error)) (T, error) {
	var zero T
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	type outcome struct {
		result T
		err    error
	}
	done := make(chan outcome, 1)
	go func() {
		result, err := fn()
		done <- outcome{result: result, err: err}
	}()
	select {
	case result := <-done:
		return result.result, result.err
	case <-ctx.Done():
		return zero, ctx.Err()
	}
}
