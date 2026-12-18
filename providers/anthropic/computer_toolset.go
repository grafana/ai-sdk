package anthropic

import (
	"bytes"
	"encoding/json"
	"fmt"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/packages/param"
	"github.com/anthropics/anthropic-sdk-go/v2/packages/respjson"
	"github.com/grafana/ai-sdk/provider"
)

const (
	computerToolsetID   = "anthropic.computer_toolset_20260801"
	computerToolsetName = "computer"
)

var computerToolsetMembers = map[string]struct{}{
	"screenshot": {}, "zoom": {}, "left_click": {}, "right_click": {}, "middle_click": {},
	"double_click": {}, "triple_click": {}, "left_click_drag": {}, "mouse_move": {},
	"left_mouse_down": {}, "left_mouse_up": {}, "cursor_position": {}, "scroll": {},
	"type": {}, "key": {}, "hold_key": {}, "wait": {},
}

type computerToolsetMemberConfig struct {
	Enabled      *bool `json:"enabled,omitempty"`
	DeferLoading *bool `json:"defer_loading,omitempty"`
}

func validateComputerToolsetDeclarations(tools []provider.Tool) error {
	declared := false
	for _, tool := range tools {
		if tool.Type == provider.ToolTypeProvider && tool.ID == computerToolsetID {
			if declared {
				return fmt.Errorf("anthropic: only one computer toolset declaration is allowed")
			}
			declared = true
		}
	}
	return nil
}

func validateToolsetName(field respjson.Field) error {
	raw := field.Raw()
	if raw != respjson.Omitted && raw != respjson.Null && (raw[0] != '"' || !field.Valid()) {
		return fmt.Errorf("anthropic: toolset_name must be a string or null")
	}
	return nil
}

func prepareComputerToolset(args map[string]json.RawMessage) (*anthropic.BetaComputerToolset20260801Param, error) {
	tool := &anthropic.BetaComputerToolset20260801Param{}
	raw, ok := args["configs"]
	if !ok {
		return tool, nil
	}
	var memberArgs map[string]json.RawMessage
	if err := json.Unmarshal(raw, &memberArgs); err != nil || memberArgs == nil {
		return nil, fmt.Errorf("anthropic: computer toolset configs must be an object")
	}
	configs := make(map[string]computerToolsetMemberConfig, len(memberArgs))
	for member, rawConfig := range memberArgs {
		if _, ok := computerToolsetMembers[member]; !ok {
			return nil, fmt.Errorf("anthropic: unknown computer toolset member %q", member)
		}
		var config *struct {
			Enabled      json.RawMessage `json:"enabled"`
			DeferLoading json.RawMessage `json:"deferLoading"`
		}
		if err := json.Unmarshal(rawConfig, &config); err != nil || config == nil {
			return nil, fmt.Errorf("anthropic: computer toolset config for %q must be an object", member)
		}
		var wire computerToolsetMemberConfig
		for _, field := range []struct {
			name string
			raw  json.RawMessage
			dest **bool
		}{
			{"enabled", config.Enabled, &wire.Enabled},
			{"deferLoading", config.DeferLoading, &wire.DeferLoading},
		} {
			if field.raw != nil {
				if err := json.Unmarshal(field.raw, field.dest); err != nil || *field.dest == nil {
					return nil, fmt.Errorf("anthropic: computer toolset config %q.%s must be a boolean", member, field.name)
				}
			}
		}
		configs[member] = wire
	}
	tool.Configs = param.Override[anthropic.BetaComputerToolsetConfigsParam](configs)
	return tool, nil
}

func (m toolNameMapping) resolveComputerToolsetMember(toolsetName, member string) (string, error) {
	_, known := computerToolsetMembers[member]
	if toolsetName != computerToolsetName || !known || m.preparedComputerToolset == nil {
		return "", fmt.Errorf("anthropic: unavailable toolset member %s.%s", toolsetName, member)
	}
	override, _ := m.preparedComputerToolset.Configs.Overrides()
	configs, _ := override.(map[string]computerToolsetMemberConfig)
	if enabled := configs[member].Enabled; enabled != nil && !*enabled {
		return "", fmt.Errorf("anthropic: unavailable toolset member %s.%s", toolsetName, member)
	}
	return m.computerToolsetCustomName, nil
}

func computerToolsetInput(member string, raw json.RawMessage) (json.RawMessage, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return nil, fmt.Errorf("anthropic: invalid toolset member input JSON")
	}
	if raw[0] != '{' && json.Valid(raw) {
		return nil, fmt.Errorf("anthropic: invalid toolset member input: expected an object")
	}
	var input map[string]json.RawMessage
	if err := json.Unmarshal(raw, &input); err != nil {
		return nil, fmt.Errorf("anthropic: invalid toolset member input JSON: %w", err)
	}
	action, err := json.Marshal(member)
	if err != nil {
		return nil, err
	}
	input["action"] = action
	return json.Marshal(input)
}

func (m toolNameMapping) toolsetForPart(p provider.ContentPart) string {
	if m.computerToolsetCustomName != "" && p.ToolName == m.computerToolsetCustomName {
		return computerToolsetName
	}
	meta, _, _ := provider.ResolveOption[struct {
		Name string `json:"toolsetName"`
	}](p.ProviderOptions, "anthropic")
	return meta.Name
}

func toolsetReplayAction(input any) (string, bool) {
	var fields struct {
		Action *string `json:"action"`
	}
	raw, ok := input.(json.RawMessage)
	if !ok || json.Unmarshal(raw, &fields) != nil || fields.Action == nil {
		return "", false
	}
	return *fields.Action, true
}
