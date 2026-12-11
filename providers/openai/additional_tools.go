package openai

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/grafana/ai-sdk/provider"
	"github.com/openai/openai-go/v4/responses"
)

// OpenAIAdditionalToolType identifies a definition loaded from result history.
type OpenAIAdditionalToolType string

const (
	// OpenAIAdditionalToolFunction declares a function tool.
	OpenAIAdditionalToolFunction OpenAIAdditionalToolType = "function"
	// OpenAIAdditionalToolCustom declares a tool with free-form or grammar input.
	OpenAIAdditionalToolCustom OpenAIAdditionalToolType = "custom"
	// OpenAIAdditionalToolNamespace groups function tools.
	OpenAIAdditionalToolNamespace OpenAIAdditionalToolType = "namespace"
)

// OpenAIAdditionalTool is a native Responses definition used to select a tool
// registered for the request by type and name. A namespace also selects members
// by name. The provider sends the registered definitions, not history values.
// Function selectors require Parameters; namespaces require Description and Tools.
type OpenAIAdditionalTool struct {
	Type         OpenAIAdditionalToolType    `json:"type"`
	Name         string                      `json:"name"`
	Description  *string                     `json:"description,omitempty"`
	Parameters   json.RawMessage             `json:"parameters,omitempty"`
	Strict       *bool                       `json:"strict,omitempty"`
	DeferLoading *bool                       `json:"defer_loading,omitempty"`
	Format       *OpenAIAdditionalToolFormat `json:"format,omitempty"`
	Tools        []OpenAIAdditionalTool      `json:"tools,omitzero"`
}

// OpenAIAdditionalToolFormatType identifies the input format of a custom tool.
type OpenAIAdditionalToolFormatType string

const (
	// OpenAIAdditionalToolFormatText accepts unconstrained text.
	OpenAIAdditionalToolFormatText OpenAIAdditionalToolFormatType = "text"
	// OpenAIAdditionalToolFormatGrammar uses a grammar definition.
	OpenAIAdditionalToolFormatGrammar OpenAIAdditionalToolFormatType = "grammar"
)

// OpenAIAdditionalToolGrammarSyntax identifies the grammar language.
type OpenAIAdditionalToolGrammarSyntax string

const (
	// OpenAIAdditionalToolGrammarRegex selects a regular expression.
	OpenAIAdditionalToolGrammarRegex OpenAIAdditionalToolGrammarSyntax = "regex"
	// OpenAIAdditionalToolGrammarLark selects a Lark grammar.
	OpenAIAdditionalToolGrammarLark OpenAIAdditionalToolGrammarSyntax = "lark"
)

// OpenAIAdditionalToolFormat describes the accepted input for a custom tool.
// A grammar format requires both Syntax and Definition.
type OpenAIAdditionalToolFormat struct {
	Type       OpenAIAdditionalToolFormatType    `json:"type"`
	Syntax     OpenAIAdditionalToolGrammarSyntax `json:"syntax,omitempty"`
	Definition *string                           `json:"definition,omitempty"`
}

func (r *additionalToolResolver) appendItems(items []responses.ResponseInputItemUnionParam, warnings []provider.Warning, part provider.ContentPart) ([]responses.ResponseInputItemUnionParam, []provider.Warning, error) {
	namespace := r.optionsName
	raw, err := resultAdditionalToolsOption(part.ProviderOptions, namespace)
	if err == nil && raw == nil && namespace != providerName {
		namespace = providerName
		raw, err = resultAdditionalToolsOption(part.ProviderOptions, namespace)
	}
	if err != nil {
		return nil, nil, fmt.Errorf("openai: %s.additionalTools: %w", namespace, err)
	}
	if raw == nil {
		return items, warnings, nil
	}
	var definitions []json.RawMessage
	if err := json.Unmarshal(raw, &definitions); err != nil || definitions == nil {
		return nil, nil, fmt.Errorf("openai: %s.additionalTools must be an array", namespace)
	}
	if len(definitions) == 0 {
		return items, warnings, nil
	}
	entries := make([]additionalToolSelector, len(definitions))
	for i, definition := range definitions {
		entry, err := validateAdditionalTool(definition, false)
		if err != nil {
			return nil, nil, fmt.Errorf("openai: %s.additionalTools[%d]: %w", namespace, i, err)
		}
		entries[i] = entry
	}
	tools, warnings, err := r.resolveEntries(entries, warnings)
	if err != nil {
		return nil, nil, err
	}
	if len(tools) > 0 {
		items = append(items, responses.ResponseInputItemParamOfAdditionalTools(tools))
	}
	return items, warnings, nil
}

func resultAdditionalToolsOption(opts provider.ProviderOptions, namespace string) (json.RawMessage, error) {
	var tools []OpenAIAdditionalTool
	switch opt := opts[namespace].(type) {
	case OpenAIPartOptions:
		tools = opt.AdditionalTools
	case *OpenAIPartOptions:
		if opt != nil {
			tools = opt.AdditionalTools
		}
	case provider.RawProviderOption:
		if len(opt.Raw) == 0 {
			return nil, nil
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(opt.Raw, &fields); err != nil {
			return nil, fmt.Errorf("expected a provider options object")
		}
		return fields["additionalTools"], nil
	}
	if tools == nil {
		return nil, nil
	}
	return json.Marshal(tools)
}

type additionalToolFields map[string]json.RawMessage

func (f additionalToolFields) matches(key, prefixes string, optional bool) bool {
	value := bytes.TrimSpace(f[key])
	if len(value) == 0 {
		return optional
	}
	return strings.IndexByte(prefixes, value[0]) >= 0
}

func (f additionalToolFields) string(key string) string {
	var value string
	_ = json.Unmarshal(f[key], &value)
	return value
}

func (f additionalToolFields) allows(keys ...string) bool {
	for field := range f {
		if !slices.Contains(keys, field) {
			return false
		}
	}
	return true
}

type additionalToolSelector struct {
	key          additionalToolKey
	strict       *bool
	deferLoading *bool
	members      []string
}

func validateAdditionalTool(raw json.RawMessage, functionOnly bool) (additionalToolSelector, error) {
	var selector additionalToolSelector
	var fields additionalToolFields
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		return selector, fmt.Errorf("definition must be an object")
	}
	selector.key = additionalToolKey{kind: OpenAIAdditionalToolType(fields.string("type")), name: fields.string("name")}
	if selector.key.name == "" || !fields.matches("description", `"`, true) {
		return selector, fmt.Errorf("expected a nonempty name and a string description if present")
	}
	if functionOnly && selector.key.kind != OpenAIAdditionalToolFunction {
		return selector, fmt.Errorf("namespace children must be function definitions")
	}
	switch selector.key.kind {
	case OpenAIAdditionalToolFunction:
		if !fields.allows("type", "name", "description", "parameters", "strict", "defer_loading") ||
			!fields.matches("parameters", "{", false) || !fields.matches("strict", "tf", true) || !fields.matches("defer_loading", "tf", true) {
			return selector, fmt.Errorf("invalid function definition")
		}
		if raw := fields["strict"]; raw != nil {
			selector.strict = new(string(bytes.TrimSpace(raw)) == "true")
		}
		if raw := fields["defer_loading"]; raw != nil {
			selector.deferLoading = new(string(bytes.TrimSpace(raw)) == "true")
		}
	case OpenAIAdditionalToolCustom:
		if !fields.allows("type", "name", "description", "format") {
			return selector, fmt.Errorf("invalid custom definition")
		}
		if raw := fields["format"]; raw != nil {
			var format additionalToolFields
			if err := json.Unmarshal(raw, &format); err != nil {
				return selector, fmt.Errorf("custom format must be an object")
			}
			if err := validateAdditionalToolFormat(format); err != nil {
				return selector, err
			}
		}
	case OpenAIAdditionalToolNamespace:
		var children []json.RawMessage
		if !fields.allows("type", "name", "description", "tools") || !fields.matches("description", `"`, false) ||
			json.Unmarshal(fields["tools"], &children) != nil || len(children) == 0 {
			return selector, fmt.Errorf("expected a namespace description and a nonempty tools list")
		}
		selector.members = make([]string, 0, len(children))
		for i, child := range children {
			member, err := validateAdditionalTool(child, true)
			if err != nil {
				return selector, fmt.Errorf("tools[%d]: %w", i, err)
			}
			selector.members = append(selector.members, member.key.name)
		}
	default:
		return selector, fmt.Errorf("expected a function, custom or namespace definition")
	}
	return selector, nil
}

func validateAdditionalToolFormat(fields additionalToolFields) error {
	if fields == nil {
		return fmt.Errorf("custom format must be an object")
	}
	switch OpenAIAdditionalToolFormatType(fields.string("type")) {
	case OpenAIAdditionalToolFormatText:
		if fields.allows("type") {
			return nil
		}
	case OpenAIAdditionalToolFormatGrammar:
		syntax := OpenAIAdditionalToolGrammarSyntax(fields.string("syntax"))
		if fields.allows("type", "syntax", "definition") && fields.matches("definition", `"`, false) &&
			(syntax == OpenAIAdditionalToolGrammarRegex || syntax == OpenAIAdditionalToolGrammarLark) {
			return nil
		}
	}
	return fmt.Errorf("invalid custom format")
}
