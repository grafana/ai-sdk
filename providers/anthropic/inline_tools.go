package anthropic

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/packages/param"
	"github.com/grafana/ai-sdk/provider"
)

type inlineToolDefinition struct {
	sdkName         string
	providerName    string
	definition      anthropic.BetaToolUnionParam
	hasCacheControl bool
}

func isInlineComputerTool(tool provider.Tool) bool {
	return tool.Type == provider.ToolTypeProvider && strings.HasPrefix(tool.ID, "anthropic.computer_")
}

func validateInlineTool(tool provider.Tool) error {
	switch tool.Type {
	case provider.ToolTypeFunction:
		raw := bytes.TrimSpace(tool.InputSchema)
		if len(raw) == 0 || raw[0] != '{' || !json.Valid(raw) {
			return fmt.Errorf("inputSchema must be an object")
		}
	case provider.ToolTypeProvider:
		if tool.ID == "" {
			return fmt.Errorf("id is required")
		}
	default:
		return fmt.Errorf("type %q is not supported", tool.Type)
	}
	return provider.ValidateTools([]provider.Tool{tool})
}

func inlineToolsFromPrompt(prompt []provider.Message) ([]provider.Tool, error) {
	var tools []provider.Tool
	for _, msg := range prompt {
		if msg.Role != provider.RoleSystem {
			continue
		}
		opts, err := resolveAnthropicSystemMessageOptions(msg.ProviderOptions)
		if err != nil {
			return nil, fmt.Errorf("anthropic: invalid system message provider options: %w", err)
		}
		for _, change := range opts.ToolChanges {
			if change.Tool != nil && !isInlineComputerTool(*change.Tool) {
				tools = append(tools, *change.Tool)
			}
		}
	}
	return tools, nil
}

func convertInlineTool(v *cacheControlValidator, tool provider.Tool, supportsStrictTools bool) (*inlineToolDefinition, []provider.Warning, []string, error) {
	definitions, warnings, betas, err := convertToolsWithStrictTools(v, []provider.Tool{tool}, false, supportsStrictTools)
	if err != nil || len(definitions) == 0 {
		return nil, warnings, betas, err
	}
	definition := definitions[0]
	result := &inlineToolDefinition{sdkName: tool.Name, providerName: *definition.GetName(), definition: definition}
	if cc := definition.GetCacheControl(); cc != nil {
		result.hasCacheControl = !param.IsOmitted(*cc)
	}
	if isWebTool(tool.ID) {
		encoded, err := json.Marshal(definition)
		if err != nil {
			return nil, nil, nil, err
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(encoded, &fields); err != nil {
			return nil, nil, nil, err
		}
		for _, entry := range []struct{ argument, wire string }{{"maxUses", "max_uses"}, {"maxContentTokens", "max_content_tokens"}} {
			if entry.argument == "maxContentTokens" && strings.HasPrefix(tool.ID, "anthropic.web_search_") {
				continue
			}
			if value, ok := tool.Args[entry.argument]; ok {
				fields[entry.wire] = value
			}
		}
		result.definition = param.Override[anthropic.BetaToolUnionParam](fields)
	}
	return result, warnings, betas, nil
}

func validateInlineToolChoice(definitions []inlineToolDefinition, choice provider.ToolChoice, tools []provider.Tool, mapping toolNameMapping, jsonFallback bool) error {
	selectedName := choice.ToolName
	if jsonFallback && choice.Type == provider.ToolChoiceTool {
		functionSelected := false
		for _, tool := range tools {
			if tool.Name == choice.ToolName {
				functionSelected = tool.Type == provider.ToolTypeFunction
				break
			}
		}
		if !functionSelected {
			selectedName = mapping.toProviderToolName(choice.ToolName)
		}
	}
	for _, definition := range definitions {
		if choice.Type == provider.ToolChoiceNone || (jsonFallback && definition.sdkName != choice.ToolName) || definition.providerName != selectedName {
			return fmt.Errorf("anthropic: inline tool %q conflicts with tool choice %q (%s); inline definitions must respect the tool choice when forced tool use falls back or the JSON response tool is used", definition.providerName, choice.ToolName, choice.Type)
		}
	}
	return nil
}

// MarshalJSON encodes an inline definition or a tool reference.
func (change ToolChange) MarshalJSON() ([]byte, error) {
	type wireChange struct {
		Type     ToolChangeType `json:"type"`
		ToolName *string        `json:"toolName,omitempty"`
		Tool     *provider.Tool `json:"tool,omitempty"`
	}
	wire := wireChange{Type: change.Type, Tool: change.Tool}
	if change.Tool == nil || change.ToolName != "" {
		wire.ToolName = &change.ToolName
		wire.Tool = nil
	}
	return json.Marshal(wire)
}

// UnmarshalJSON decodes a tool reference or an inline addition.
func (change *ToolChange) UnmarshalJSON(data []byte) error {
	var fields struct {
		Type     ToolChangeType  `json:"type"`
		ToolName json.RawMessage `json:"toolName"`
		Tool     json.RawMessage `json:"tool"`
	}
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	var name string
	if len(fields.ToolName) > 0 && !bytes.Equal(bytes.TrimSpace(fields.ToolName), []byte("null")) && json.Unmarshal(fields.ToolName, &name) == nil {
		*change = ToolChange{Type: fields.Type, ToolName: name}
		return nil
	}
	if fields.Type != ToolAddition {
		return fmt.Errorf("toolName is required for a tool removal")
	}
	var toolFields map[string]json.RawMessage
	if err := json.Unmarshal(fields.Tool, &toolFields); err != nil {
		return fmt.Errorf("toolName or tool is required: %w", err)
	}
	if toolFields == nil {
		return fmt.Errorf("toolName or tool is required")
	}
	rawName, ok := toolFields["name"]
	if !ok || bytes.Equal(bytes.TrimSpace(rawName), []byte("null")) || json.Unmarshal(rawName, &name) != nil {
		return fmt.Errorf("tool.name must be a string")
	}
	if args, ok := toolFields["args"]; ok {
		var object map[string]json.RawMessage
		if json.Unmarshal(args, &object) != nil || object == nil {
			return fmt.Errorf("tool.args must be an object")
		}
	}
	var tool provider.Tool
	if err := json.Unmarshal(fields.Tool, &tool); err != nil {
		return err
	}
	*change = ToolChange{Type: fields.Type, Tool: &tool}
	return nil
}
