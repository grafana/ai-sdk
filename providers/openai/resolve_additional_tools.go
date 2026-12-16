package openai

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf16"

	"github.com/grafana/ai-sdk/provider"
	"github.com/openai/openai-go/v4/packages/param"
	"github.com/openai/openai-go/v4/responses"
	"github.com/openai/openai-go/v4/shared"
)

type additionalToolKey struct {
	kind OpenAIAdditionalToolType
	name string
}

type additionalToolResolution struct {
	tool     responses.ToolUnionParam
	found    bool
	warnings []provider.Warning
}

type additionalToolResolver struct {
	tools           []provider.Tool
	optionsName     string
	allowed         map[string]bool
	cache           map[additionalToolKey]additionalToolResolution
	seenWarnings    map[provider.Warning]bool
	droppedToolSet  map[string]bool
	droppedToolList []string
}

func newAdditionalToolResolver(tools []provider.Tool, optionsName string, selection *AllowedToolsOption, mapping toolNameMapping) *additionalToolResolver {
	r := &additionalToolResolver{tools: tools, optionsName: optionsName}
	if selection != nil {
		r.allowed = make(map[string]bool, len(selection.ToolNames))
		for _, name := range selection.ToolNames {
			r.allowed[mapping.toProviderToolName(name)] = true
		}
	}
	return r
}

func (r *additionalToolResolver) resolveEntries(entries []additionalToolSelector, warnings []provider.Warning) ([]responses.ToolUnionParam, []provider.Warning, error) {
	var tools []responses.ToolUnionParam
	seen := make(map[string]bool, len(entries))
	for _, entry := range entries {
		resolved, err := r.resolve(entry.key)
		if err != nil {
			return nil, nil, err
		}
		if !resolved.found {
			r.drop(entry.key.name)
			continue
		}
		for _, warning := range resolved.warnings {
			warnings = r.appendWarning(warnings, warning)
		}

		tool := resolved.tool
		switch {
		case tool.OfFunction != nil:
			if fields := mismatchedAdditionalToolFields(entry, tool.OfFunction); len(fields) != 0 {
				warnings = r.appendWarning(warnings, additionalToolWarning(
					fmt.Sprintf("additionalTools entry %q", tool.OfFunction.Name),
					"the history entry sets "+strings.Join(fields, " and ")+" differently from the registered tool; the registered definition is sent"))
			}
		case tool.OfNamespace != nil:
			tool = r.narrowNamespace(tool.OfNamespace, entry.members)
			if tool.OfNamespace == nil {
				continue
			}
		case tool.OfCustom == nil:
			continue
		}

		if len(entries) > 1 {
			encoded, err := json.Marshal(tool)
			if err != nil {
				return nil, nil, fmt.Errorf("openai: encoding registered additional tool: %w", err)
			}
			key := string(encoded)
			if seen[key] {
				continue
			}
			seen[key] = true
		}
		tools = append(tools, tool)
	}
	return tools, warnings, nil
}

func (r *additionalToolResolver) resolve(key additionalToolKey) (additionalToolResolution, error) {
	if result, ok := r.cache[key]; ok {
		return result, nil
	}
	result, err := r.find(key)
	if err != nil {
		return result, err
	}
	if r.cache == nil {
		r.cache = make(map[additionalToolKey]additionalToolResolution)
	}
	r.cache[key] = result
	return result, nil
}

func (r *additionalToolResolver) find(key additionalToolKey) (additionalToolResolution, error) {
	if key.kind == OpenAIAdditionalToolNamespace {
		return r.findNamespace(key.name)
	}
	for _, t := range r.tools {
		if t.Name != key.name {
			continue
		}
		switch {
		case key.kind == OpenAIAdditionalToolFunction && t.Type == provider.ToolTypeFunction:
			options, err := r.functionOptions(t)
			if err != nil {
				return additionalToolResolution{}, err
			}
			if options.Namespace != nil {
				continue
			}
			if r.allowed != nil && !r.allowed[t.Name] {
				return blockedAdditionalTool(t.Name, "the tool is not part of allowedTools for this request; the entry is not loaded"), nil
			}
			if options.AllowedCallers != nil {
				return blockedAdditionalTool(t.Name, "the registered tool restricts allowed callers, which a definition loaded from history cannot express; the entry is not loaded"), nil
			}
			fn, err := additionalFunctionTool(t, options)
			return additionalToolResolution{found: true, tool: responses.ToolUnionParam{OfFunction: &fn}}, err
		case key.kind == OpenAIAdditionalToolCustom && t.Type == provider.ToolTypeProvider && t.ID == toolIDCustom:
			if r.allowed != nil && !r.allowed[t.Name] {
				return blockedAdditionalTool(t.Name, "the tool is not part of allowedTools for this request; the entry is not loaded"), nil
			}
			custom, err := additionalCustomTool(t)
			return additionalToolResolution{found: true, tool: responses.ToolUnionParam{OfCustom: &custom}}, err
		}
	}
	return additionalToolResolution{}, nil
}

func (r *additionalToolResolver) functionOptions(t provider.Tool) (OpenAIToolOptions, error) {
	if r.optionsName != providerName {
		options, ok, err := provider.ResolveOption[OpenAIToolOptions](t.ProviderOptions, r.optionsName)
		if err != nil || ok {
			return options, err
		}
	}
	return toolOptions(t)
}

func (r *additionalToolResolver) findNamespace(name string) (additionalToolResolution, error) {
	result := additionalToolResolution{}
	ns := responses.NamespaceToolParam{Name: name}
	feature := fmt.Sprintf("additionalTools namespace %q", name)
	for _, t := range r.tools {
		if t.Type != provider.ToolTypeFunction {
			continue
		}
		options, err := r.functionOptions(t)
		if err != nil {
			return result, err
		}
		if options.Namespace == nil || options.Namespace.Name != name {
			continue
		}
		if !result.found {
			result.found = true
			ns.Description = options.Namespace.Description
		} else if ns.Description != options.Namespace.Description {
			result.warnings = append(result.warnings, additionalToolWarning(
				fmt.Sprintf("conflicting descriptions for OpenAI tool namespace %q", name),
				"the first registered description is used for the loaded namespace"))
		}
		if options.AllowedCallers != nil {
			result.warnings = append(result.warnings, additionalToolWarning(feature,
				fmt.Sprintf("tool %q restricts allowed callers, which a definition loaded from history cannot express; it is not loaded", t.Name)))
			continue
		}
		fn, err := additionalFunctionTool(t, options)
		if err != nil {
			return result, err
		}
		ns.Tools = append(ns.Tools, responses.NamespaceToolToolUnionParam{OfFunction: &responses.NamespaceToolToolFunctionParam{
			Name: fn.Name, Description: fn.Description, Parameters: fn.Parameters, Strict: fn.Strict, DeferLoading: fn.DeferLoading,
		}})
	}
	if result.found && r.allowed != nil {
		return additionalToolResolution{found: true, warnings: []provider.Warning{additionalToolWarning(feature,
			"tool namespaces cannot be loaded while allowedTools restricts the callable tools; the entry is not loaded")}}, nil
	}
	if len(ns.Tools) != 0 {
		result.tool.OfNamespace = &ns
	}
	return result, nil
}

func additionalFunctionTool(t provider.Tool, options OpenAIToolOptions) (responses.FunctionToolParam, error) {
	fn, _, err := functionToolParam(t, OpenAIToolOptions{DeferLoading: options.DeferLoading}, modelCapabilities{})
	if fn.Parameters == nil {
		fn.Parameters = map[string]any{}
	}
	return fn, err
}

func additionalCustomTool(t provider.Tool) (responses.CustomToolParam, error) {
	custom := responses.CustomToolParam{Name: t.Name}
	args := additionalToolFields(t.Args)
	if !args.matches("description", `"`, true) || !args.matches("async", "tf", true) {
		return custom, fmt.Errorf("openai: invalid arguments for registered custom tool %q", t.Name)
	}
	if args["description"] != nil {
		custom.Description = param.NewOpt(args.string("description"))
	}
	if args["format"] != nil {
		var fields additionalToolFields
		if err := json.Unmarshal(args["format"], &fields); err != nil {
			return custom, fmt.Errorf("openai: registered custom tool %q format: %w", t.Name, err)
		}
		format := additionalToolFields{"type": fields["type"]}
		if OpenAIAdditionalToolFormatType(fields.string("type")) == OpenAIAdditionalToolFormatGrammar {
			format["syntax"], format["definition"] = fields["syntax"], fields["definition"]
		}
		if err := validateAdditionalToolFormat(format); err != nil {
			return custom, fmt.Errorf("openai: registered custom tool %q format: %w", t.Name, err)
		}
		custom.Format = param.Override[shared.CustomToolInputFormatUnionParam](format)
	}
	return custom, nil
}

func (r *additionalToolResolver) narrowNamespace(ns *responses.NamespaceToolParam, names []string) responses.ToolUnionParam {
	selected := make(map[string]bool, len(names))
	for _, name := range names {
		selected[name] = true
	}
	found := make(map[string]bool, len(names))
	narrowed := responses.NamespaceToolParam{Name: ns.Name, Description: ns.Description}
	for _, tool := range ns.Tools {
		if name := tool.OfFunction.Name; selected[name] {
			found[name] = true
			narrowed.Tools = append(narrowed.Tools, tool)
		}
	}
	for _, name := range names {
		if !found[name] {
			r.drop(name)
		}
	}
	if len(narrowed.Tools) == 0 {
		return responses.ToolUnionParam{}
	}
	return responses.ToolUnionParam{OfNamespace: &narrowed}
}

func mismatchedAdditionalToolFields(entry additionalToolSelector, fn *responses.FunctionToolParam) []string {
	var fields []string
	if entry.strict != nil && *entry.strict != fn.Strict.Value {
		fields = append(fields, "strict")
	}
	if entry.deferLoading != nil && *entry.deferLoading != fn.DeferLoading.Value {
		fields = append(fields, "defer_loading")
	}
	return fields
}

func additionalToolWarning(feature, details string) provider.Warning {
	return provider.Warning{Type: provider.WarnUnsupported, Feature: feature, Details: details}
}

func blockedAdditionalTool(name, details string) additionalToolResolution {
	return additionalToolResolution{found: true, warnings: []provider.Warning{additionalToolWarning(fmt.Sprintf("additionalTools entry %q", name), details)}}
}

func (r *additionalToolResolver) appendWarning(warnings []provider.Warning, warning provider.Warning) []provider.Warning {
	if r.seenWarnings == nil {
		r.seenWarnings = make(map[provider.Warning]bool)
	}
	if r.seenWarnings[warning] {
		return warnings
	}
	r.seenWarnings[warning] = true
	return append(warnings, warning)
}

func (r *additionalToolResolver) drop(name string) {
	if r.droppedToolSet == nil {
		r.droppedToolSet = make(map[string]bool)
	}
	if !r.droppedToolSet[name] {
		r.droppedToolSet[name] = true
		r.droppedToolList = append(r.droppedToolList, name)
	}
}

func (r *additionalToolResolver) appendDroppedWarning(warnings []provider.Warning) []provider.Warning {
	if len(r.droppedToolList) == 0 {
		return warnings
	}
	const maxNames = 5
	var names []string
	for _, name := range r.droppedToolList[:min(maxNames, len(r.droppedToolList))] {
		names = append(names, quoteDroppedAdditionalToolName(name))
	}
	listed := strings.Join(names, ", ")
	if extra := len(r.droppedToolList) - len(names); extra > 0 {
		listed += fmt.Sprintf(" and %d more", extra)
	}
	return append(warnings, additionalToolWarning("additionalTools",
		"additional tool definitions are only sent for tools registered in the request; dropped the definitions of unregistered tools: "+listed))
}

func quoteDroppedAdditionalToolName(name string) string {
	const maxUTF16Units = 80
	remaining := maxUTF16Units
	for index, char := range name {
		if remaining == 0 {
			name = name[:index] + "..."
			break
		}
		if remaining == 1 && utf16.RuneLen(char) == 2 {
			high, _ := utf16.EncodeRune(char)
			prefix, _ := marshalToolInput(name[:index])
			return fmt.Sprintf(`%s\u%04x..."`, prefix[:len(prefix)-1], high)
		}
		remaining -= utf16.RuneLen(char)
	}
	encoded, _ := marshalToolInput(name)
	return string(encoded)
}
