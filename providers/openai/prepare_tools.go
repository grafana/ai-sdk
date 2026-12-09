package openai

import (
	"encoding/json"
	"fmt"

	"github.com/grafana/ai-sdk/provider"
	"github.com/openai/openai-go/v3/packages/param"
	"github.com/openai/openai-go/v3/responses"
	"github.com/openai/openai-go/v3/shared"
)

// Provider tool ids recognized by the OpenAI Responses provider.
const (
	toolIDWebSearch        = "openai.web_search"
	toolIDWebSearchPreview = "openai.web_search_preview"
	toolIDCodeInterpreter  = "openai.code_interpreter"
	toolIDFileSearch       = "openai.file_search"
	toolIDImageGeneration  = "openai.image_generation"
	toolIDLocalShell       = "openai.local_shell"
	toolIDShell            = "openai.shell"
	toolIDApplyPatch       = "openai.apply_patch"
	toolIDComputer         = "openai.computer"
	toolIDMCP              = "openai.mcp"
	toolIDToolSearch       = "openai.tool_search"
	toolIDProgrammatic     = "openai.programmatic_tool_calling"
	toolIDCustom           = "openai.custom"
)

type shellNetworkPolicyArg struct {
	Type           string   `json:"type"`
	AllowedDomains []string `json:"allowedDomains"`
	DomainSecrets  []struct {
		Domain string `json:"domain"`
		Name   string `json:"name"`
		Value  string `json:"value"`
	} `json:"domainSecrets"`
}

// prepareTools converts CallOptions tools and tool choice into the Responses
// request, returning warnings for unsupported tools. It also records tool
// presence flags on the buildResult for include auto-population.
func prepareTools(body *responses.ResponseNewParams, opts provider.CallOptions, popts OpenAIResponsesOptions, caps modelCapabilities, br *buildResult) ([]provider.Warning, error) {
	var warnings []provider.Warning

	if len(opts.Tools) == 0 {
		return nil, nil
	}

	var tools []responses.ToolUnionParam
	namespaceTools := map[string]*responses.NamespaceToolParam{}
	allowed := newAllowedToolIndex()

	for _, t := range opts.Tools {
		switch t.Type {
		case provider.ToolTypeFunction:
			openaiOptions, err := toolOptions(t)
			if err != nil {
				return nil, err
			}
			if openaiOptions.Namespace != nil {
				namespace := openaiOptions.Namespace
				namespaceTool := namespaceTools[namespace.Name]
				if namespaceTool == nil {
					namespaceTool = &responses.NamespaceToolParam{
						Name:        namespace.Name,
						Description: namespace.Description,
					}
					namespaceTools[namespace.Name] = namespaceTool
					tools = append(tools, responses.ToolUnionParam{OfNamespace: namespaceTool})
				} else if namespaceTool.Description != namespace.Description {
					return nil, fmt.Errorf("openai: conflicting descriptions for OpenAI tool namespace %q", namespace.Name)
				}
				fn, schemaWarnings, err := namespaceFunctionTool(t, openaiOptions, caps)
				if err != nil {
					return nil, err
				}
				warnings = append(warnings, schemaWarnings...)
				namespaceTool.Tools = append(namespaceTool.Tools, fn)
				allowed.record(t.Name, allowedToolResolution{reason: "tools inside an OpenAI tool namespace are not visible to tool_choice.allowed_tools"}, "")
				continue
			}
			fn, schemaWarnings, err := functionTool(t, openaiOptions, caps)
			if err != nil {
				return nil, err
			}
			warnings = append(warnings, schemaWarnings...)
			tools = append(tools, fn)
			resolution := allowedToolResolution{kind: allowedToolFunction, name: t.Name}
			if openaiOptions.DeferLoading != nil && *openaiOptions.DeferLoading {
				resolution = allowedToolResolution{reason: "deferred tools are not visible to tool_choice.allowed_tools"}
			}
			allowed.record(t.Name, resolution, "")

		case provider.ToolTypeProvider:
			tool, w, ok, err := providerTool(t, caps, br)
			if err != nil {
				return nil, err
			}
			if !ok {
				warnings = append(warnings, w...)
				continue
			}
			warnings = append(warnings, w...)
			tools = append(tools, tool)
			allowed.record(t.Name, providerAllowedToolResolution(t, tool), br.toolNameMapping.toProviderToolName(t.Name))

		default:
			warnings = append(warnings, provider.Warning{
				Type:    provider.WarnUnsupported,
				Feature: "tool",
				Details: "unsupported tool type",
			})
		}
	}

	if len(tools) > 0 {
		body.Tools = tools
	}

	if popts.AllowedTools != nil {
		choiceWarnings, err := applyAllowedTools(body, popts.AllowedTools, allowed, br.toolNameMapping)
		warnings = append(warnings, choiceWarnings...)
		return warnings, err
	}
	applyToolChoice(body, opts.ToolChoice, opts.Tools, br.toolNameMapping)
	return warnings, nil
}

func functionTool(t provider.Tool, options OpenAIToolOptions, caps modelCapabilities) (responses.ToolUnionParam, []provider.Warning, error) {
	fn, warnings, err := functionToolParam(t, options, caps)
	if err != nil {
		return responses.ToolUnionParam{}, nil, err
	}
	return responses.ToolUnionParam{OfFunction: &fn}, warnings, nil
}

func functionToolParam(t provider.Tool, options OpenAIToolOptions, caps modelCapabilities) (responses.FunctionToolParam, []provider.Warning, error) {
	var params map[string]any
	var warnings []provider.Warning
	if len(t.InputSchema) > 0 {
		var err error
		params, warnings, err = normalizeOpenAIJSONSchema(t.InputSchema)
		if err != nil {
			return responses.FunctionToolParam{}, nil, fmt.Errorf("openai: function tool %q input schema: %w", t.Name, err)
		}
	}
	fn := responses.FunctionToolParam{
		Name:       t.Name,
		Parameters: params,
	}
	fn.Strict = param.NewOpt(false)
	if t.Strict != nil {
		fn.Strict = param.NewOpt(*t.Strict)
	}
	if t.Description != "" {
		fn.Description = param.NewOpt(t.Description)
	}
	if async, warning := supportedAsyncToolOption(options.Async, caps, t.Name); warning != nil {
		warnings = append(warnings, *warning)
	} else if async != nil {
		fn.Async = param.NewOpt(*async)
	}
	if options.DeferLoading != nil {
		fn.DeferLoading = param.NewOpt(*options.DeferLoading)
	}
	for _, caller := range options.AllowedCallers {
		fn.AllowedCallers = append(fn.AllowedCallers, string(caller))
	}
	if len(options.OutputSchema) > 0 && !isJSONNull(options.OutputSchema) {
		output, outputWarnings, err := normalizeOpenAIJSONSchema(options.OutputSchema)
		if err != nil {
			return responses.FunctionToolParam{}, nil, fmt.Errorf("openai: function tool %q output schema: %w", t.Name, err)
		}
		fn.OutputSchema = output
		warnings = append(warnings, outputWarnings...)
	}
	return fn, warnings, nil
}

func namespaceFunctionTool(t provider.Tool, options OpenAIToolOptions, caps modelCapabilities) (responses.NamespaceToolToolUnionParam, []provider.Warning, error) {
	fn, warnings, err := functionToolParam(t, options, caps)
	if err != nil {
		return responses.NamespaceToolToolUnionParam{}, nil, err
	}
	namespaceFn := responses.NamespaceToolToolFunctionParam{
		Name:           fn.Name,
		Async:          fn.Async,
		Parameters:     fn.Parameters,
		Strict:         fn.Strict,
		Description:    fn.Description,
		DeferLoading:   fn.DeferLoading,
		AllowedCallers: fn.AllowedCallers,
		OutputSchema:   fn.OutputSchema,
	}
	return responses.NamespaceToolToolUnionParam{OfFunction: &namespaceFn}, warnings, nil
}

func providerTool(t provider.Tool, caps modelCapabilities, br *buildResult) (responses.ToolUnionParam, []provider.Warning, bool, error) {
	switch t.ID {
	case toolIDWebSearch:
		if br.webSearchToolName == "" {
			br.webSearchToolName = t.Name
		}
		br.hasWebSearchTool = true
		return webSearchTool(t), nil, true, nil

	case toolIDWebSearchPreview:
		if br.webSearchToolName == "" {
			br.webSearchToolName = t.Name
		}
		br.hasWebSearchTool = true
		return responses.ToolUnionParam{OfWebSearchPreview: webSearchPreviewTool(t)}, nil, true, nil

	case toolIDCodeInterpreter:
		br.hasCodeInterpreterTool = true
		tool, err := codeInterpreterTool(t)
		return tool, nil, err == nil, err

	case toolIDFileSearch:
		return fileSearchTool(t), nil, true, nil

	case toolIDMCP:
		tool, err := mcpTool(t)
		return responses.ToolUnionParam{OfMcp: tool}, nil, err == nil, err

	case toolIDCustom:
		tool, warnings, err := customTool(t, caps)
		if err != nil {
			return responses.ToolUnionParam{}, nil, false, err
		}
		return responses.ToolUnionParam{OfCustom: tool}, warnings, true, nil

	case toolIDImageGeneration:
		return responses.ToolUnionParam{OfImageGeneration: imageGenerationTool(t)}, nil, true, nil

	case toolIDLocalShell:
		return responses.ToolUnionParam{OfLocalShell: &responses.ToolLocalShellParam{}}, nil, true, nil

	case toolIDShell:
		br.isShellProviderExecuted = shellEnvironmentType(t.Args) == "containerAuto" || shellEnvironmentType(t.Args) == "containerReference"
		return responses.ToolUnionParam{OfShell: shellTool(t)}, nil, true, nil

	case toolIDApplyPatch:
		return responses.ToolUnionParam{OfApplyPatch: &responses.ApplyPatchToolParam{}}, nil, true, nil

	case toolIDComputer:
		br.hasComputerTool = true
		return responses.ToolUnionParam{OfComputer: &responses.ComputerToolParam{}}, nil, true, nil

	case toolIDToolSearch:
		return responses.ToolUnionParam{OfToolSearch: toolSearchTool(t)}, nil, true, nil

	case toolIDProgrammatic:
		tool := responses.NewToolProgrammaticToolCallingParam()
		return responses.ToolUnionParam{OfProgrammaticToolCalling: &tool}, nil, true, nil

	default:
		return responses.ToolUnionParam{}, []provider.Warning{{
			Type:    provider.WarnUnsupported,
			Feature: "tool",
			Details: "unsupported provider tool: " + t.ID,
		}}, false, nil
	}
}

func toolOptions(t provider.Tool) (OpenAIToolOptions, error) {
	options, ok, err := provider.ResolveOption[OpenAIToolOptions](t.ProviderOptions, "openai")
	if err != nil || !ok {
		return OpenAIToolOptions{}, err
	}
	return options, nil
}

func webSearchTool(t provider.Tool) responses.ToolUnionParam {
	ws := responses.WebSearchToolParam{Type: "web_search"}
	var explicitFilters map[string]any
	if size := stringArg(t.Args, "searchContextSize"); size != "" {
		ws.SearchContextSize = responses.WebSearchToolSearchContextSize(size)
	}
	if rawFilters, ok := rawArg(t.Args, "filters"); ok {
		var values map[string]json.RawMessage
		if json.Unmarshal(rawFilters, &values) == nil {
			allowedDomains, allowedSet := stringSliceArgPresent(values, "allowedDomains")
			blockedDomains, blockedSet := stringSliceArgPresent(values, "blockedDomains")
			explicitFilters = map[string]any{}
			if allowedSet {
				explicitFilters["allowed_domains"] = allowedDomains
			}
			if blockedSet {
				explicitFilters["blocked_domains"] = blockedDomains
			}
		}
	}
	if loc, ok := userLocationArg[responses.WebSearchToolUserLocationParam](t.Args); ok {
		ws.UserLocation = loc
	}
	if externalWebAccess, ok := boolArg(t.Args, "externalWebAccess"); ok {
		ws.SetExtraFields(map[string]any{"external_web_access": externalWebAccess})
	}
	if explicitFilters != nil {
		data, _ := json.Marshal(ws)
		var fields map[string]any
		_ = json.Unmarshal(data, &fields)
		fields["filters"] = explicitFilters
		return param.Override[responses.ToolUnionParam](fields)
	}
	return responses.ToolUnionParam{OfWebSearch: &ws}
}

func webSearchPreviewTool(t provider.Tool) *responses.WebSearchPreviewToolParam {
	ws := responses.WebSearchPreviewToolParam{Type: "web_search_preview"}
	if size := stringArg(t.Args, "searchContextSize"); size != "" {
		ws.SearchContextSize = responses.WebSearchPreviewToolSearchContextSize(size)
	}
	if loc, ok := userLocationArg[responses.WebSearchPreviewToolUserLocationParam](t.Args); ok {
		ws.UserLocation = loc
	}
	return &ws
}

func fileSearchTool(t provider.Tool) responses.ToolUnionParam {
	fs := responses.FileSearchToolParam{
		VectorStoreIDs: stringSliceArg(t.Args, "vectorStoreIds"),
	}
	if maxResults, ok := int64Arg(t.Args, "maxNumResults"); ok {
		fs.MaxNumResults = param.NewOpt(maxResults)
	}
	if ranking, ok := fileSearchRankingArg(t.Args); ok {
		fs.RankingOptions = ranking
	}
	if raw, ok := rawArg(t.Args, "filters"); ok {
		fs.Filters = param.Override[responses.FileSearchToolFiltersUnionParam](raw)
	}
	return responses.ToolUnionParam{OfFileSearch: &fs}
}

func codeInterpreterTool(t provider.Tool) (responses.ToolUnionParam, error) {
	var tool responses.ToolCodeInterpreterParam
	container := &responses.ToolCodeInterpreterContainerCodeInterpreterContainerAutoParam{}
	tool.Container.OfCodeInterpreterToolAuto = container
	result := responses.ToolUnionParam{OfCodeInterpreter: &tool}
	raw, ok := rawArg(t.Args, "container")
	if !ok {
		return result, nil
	}
	var containerID *string
	if json.Unmarshal(raw, &containerID) == nil && containerID != nil {
		tool.Container = responses.ToolCodeInterpreterContainerUnionParam{OfString: param.NewOpt(*containerID)}
		return result, nil
	}
	args, err := decodeHostedToolArg[struct {
		FileIDs       json.RawMessage `json:"fileIds"`
		MemoryLimit   json.RawMessage `json:"memoryLimit"`
		NetworkPolicy json.RawMessage `json:"networkPolicy"`
	}](raw, "codeInterpreter.container")
	if err != nil {
		return responses.ToolUnionParam{}, err
	}
	if args.FileIDs != nil {
		container.FileIDs, err = hostedToolStringArray(args.FileIDs, "codeInterpreter.container.fileIds")
		if err != nil {
			return responses.ToolUnionParam{}, err
		}
	}
	if args.MemoryLimit != nil {
		const path = "codeInterpreter.container.memoryLimit"
		memory, err := decodeHostedToolArg[responses.ContainerAutoMemoryLimit](args.MemoryLimit, path)
		if err != nil {
			return responses.ToolUnionParam{}, err
		}
		switch memory {
		case responses.ContainerAutoMemoryLimit1g, responses.ContainerAutoMemoryLimit4g,
			responses.ContainerAutoMemoryLimit16g, responses.ContainerAutoMemoryLimit64g:
			container.MemoryLimit = string(memory)
		default:
			return responses.ToolUnionParam{}, fmt.Errorf("openai: %s must be one of 1g, 4g, 16g, or 64g", path)
		}
	}
	if args.NetworkPolicy != nil {
		container.NetworkPolicy, err = codeInterpreterNetworkPolicy(args.NetworkPolicy)
		if err != nil {
			return responses.ToolUnionParam{}, err
		}
	}
	return result, nil
}

type codeInterpreterNetworkPolicyType string

const (
	codeInterpreterNetworkDisabled  codeInterpreterNetworkPolicyType = "disabled"
	codeInterpreterNetworkAllowlist codeInterpreterNetworkPolicyType = "allowlist"
)

func codeInterpreterNetworkPolicy(raw json.RawMessage) (responses.ResponseToolSearchOutputItemParamToolCodeInterpreterContainerCodeInterpreterToolAutoNetworkPolicyUnion, error) {
	const path = "codeInterpreter.container.networkPolicy"
	var result responses.ResponseToolSearchOutputItemParamToolCodeInterpreterContainerCodeInterpreterToolAutoNetworkPolicyUnion
	policy, err := decodeHostedToolArg[struct {
		Type           codeInterpreterNetworkPolicyType `json:"type"`
		AllowedDomains json.RawMessage                  `json:"allowedDomains"`
		DomainSecrets  json.RawMessage                  `json:"domainSecrets"`
	}](raw, path)
	if err != nil {
		return result, err
	}
	switch policy.Type {
	case codeInterpreterNetworkDisabled:
		result.OfDisabled = &responses.ContainerNetworkPolicyDisabledParam{}
	case codeInterpreterNetworkAllowlist:
		domains, err := hostedToolStringArray(policy.AllowedDomains, path+".allowedDomains")
		if err != nil {
			return result, err
		}
		allowlist := &responses.ContainerNetworkPolicyAllowlistParam{AllowedDomains: domains}
		if policy.DomainSecrets != nil {
			allowlist.DomainSecrets, err = codeInterpreterDomainSecrets(policy.DomainSecrets, path+".domainSecrets")
			if err != nil {
				return result, err
			}
		}
		result.OfAllowlist = allowlist
	default:
		return result, fmt.Errorf("openai: %s.type must be disabled or allowlist", path)
	}
	return result, nil
}

func codeInterpreterDomainSecrets(raw json.RawMessage, path string) ([]responses.ContainerNetworkPolicyDomainSecretParam, error) {
	entries, err := decodeHostedToolArg[[]json.RawMessage](raw, path)
	if err != nil {
		return nil, err
	}
	secrets := make([]responses.ContainerNetworkPolicyDomainSecretParam, len(entries))
	for i, entry := range entries {
		entryPath := fmt.Sprintf("%s[%d]", path, i)
		secret, err := decodeHostedToolArg[struct {
			Domain json.RawMessage `json:"domain"`
			Name   json.RawMessage `json:"name"`
			Value  json.RawMessage `json:"value"`
		}](entry, entryPath)
		if err != nil {
			return nil, err
		}
		domain, err := decodeHostedToolArg[string](secret.Domain, entryPath+".domain")
		if err != nil {
			return nil, err
		}
		name, err := decodeHostedToolArg[string](secret.Name, entryPath+".name")
		if err != nil {
			return nil, err
		}
		value, err := decodeHostedToolArg[string](secret.Value, entryPath+".value")
		if err != nil {
			return nil, err
		}
		secrets[i] = responses.ContainerNetworkPolicyDomainSecretParam{Domain: domain, Name: name, Value: value}
	}
	return secrets, nil
}

func hostedToolStringArray(raw json.RawMessage, path string) ([]string, error) {
	entries, err := decodeHostedToolArg[[]*string](raw, path)
	if err != nil {
		return nil, err
	}
	values := make([]string, len(entries))
	for i, entry := range entries {
		if entry == nil {
			return nil, fmt.Errorf("openai: %s[%d] must be a string", path, i)
		}
		values[i] = *entry
	}
	return values, nil
}

func decodeHostedToolArg[T any](raw json.RawMessage, path string) (T, error) {
	var value *T
	if json.Unmarshal(raw, &value) != nil || value == nil {
		var zero T
		return zero, fmt.Errorf("openai: invalid %s", path)
	}
	return *value, nil
}

func imageGenerationTool(t provider.Tool) *responses.ToolImageGenerationParam {
	ig := responses.ToolImageGenerationParam{}
	if v := stringArg(t.Args, "background"); v != "" {
		ig.Background = v
	}
	if v := stringArg(t.Args, "inputFidelity"); v != "" {
		ig.InputFidelity = v
	}
	if v := stringArg(t.Args, "model"); v != "" {
		ig.Model = v
	}
	if v := stringArg(t.Args, "moderation"); v != "" {
		ig.Moderation = v
	}
	if v := stringArg(t.Args, "outputFormat"); v != "" {
		ig.OutputFormat = v
	}
	if v := stringArg(t.Args, "quality"); v != "" {
		ig.Quality = v
	}
	if v := stringArg(t.Args, "size"); v != "" {
		ig.Size = v
	}
	if v, ok := int64Arg(t.Args, "outputCompression"); ok {
		ig.OutputCompression = param.NewOpt(v)
	}
	if v, ok := int64Arg(t.Args, "partialImages"); ok {
		ig.PartialImages = param.NewOpt(v)
	}
	if mask, ok := imageGenerationMaskArg(t.Args); ok {
		ig.InputImageMask = mask
	}
	return &ig
}

func customTool(t provider.Tool, caps modelCapabilities) (*responses.CustomToolParam, []provider.Warning, error) {
	options, err := toolOptions(t)
	if err != nil {
		return nil, nil, err
	}
	custom := responses.CustomToolParam{Name: t.Name}
	var warnings []provider.Warning
	if raw, ok := rawArg(t.Args, "async"); ok {
		var value *bool
		if err := json.Unmarshal(raw, &value); err != nil {
			return nil, nil, fmt.Errorf("openai: custom tool %q async must be a boolean: %w", t.Name, err)
		}
		if value == nil {
			return nil, nil, fmt.Errorf("openai: custom tool %q async must be a boolean", t.Name)
		}
		if async, warning := supportedAsyncToolOption(value, caps, t.Name); warning != nil {
			warnings = append(warnings, *warning)
		} else if async != nil {
			custom.Async = param.NewOpt(*async)
		}
	}
	if desc := stringArg(t.Args, "description"); desc != "" {
		custom.Description = param.NewOpt(desc)
	}
	if raw, ok := rawArg(t.Args, "format"); ok {
		custom.Format = param.Override[shared.CustomToolInputFormatUnionParam](raw)
	}
	if options.DeferLoading != nil {
		custom.DeferLoading = param.NewOpt(*options.DeferLoading)
	}
	return &custom, warnings, nil
}

func supportedAsyncToolOption(value *bool, caps modelCapabilities, name string) (*bool, *provider.Warning) {
	if value == nil || !*value || caps.supportsAsyncToolCalling {
		return value, nil
	}
	return nil, &provider.Warning{
		Type: provider.WarnUnsupported, Feature: fmt.Sprintf("async tool calling for %q", name),
		Details: "Async tool calling is only supported by GPT-6 and later models.",
	}
}

func mcpTool(t provider.Tool) (*responses.ToolMcpParam, error) {
	mcp := responses.ToolMcpParam{ServerLabel: stringArg(t.Args, "serverLabel")}
	_, hasURL := rawArg(t.Args, "serverUrl")
	_, hasConnector := rawArg(t.Args, "connectorId")
	_, hasTunnel := rawArg(t.Args, "tunnelId")
	if !hasURL && !hasConnector && !hasTunnel {
		return nil, fmt.Errorf("openai: mcp requires one of serverUrl, connectorId, or tunnelId")
	}
	if hasTunnel && (hasURL || hasConnector) {
		return nil, fmt.Errorf("openai: mcp.tunnelId cannot be combined with serverUrl or connectorId")
	}
	if hasURL {
		value, err := decodeHostedToolArg[string](t.Args["serverUrl"], "mcp.serverUrl")
		if err != nil {
			return nil, err
		}
		mcp.ServerURL = param.NewOpt(value)
	}
	if hasConnector {
		value, err := decodeHostedToolArg[string](t.Args["connectorId"], "mcp.connectorId")
		if err != nil {
			return nil, err
		}
		mcp.SetExtraFields(map[string]any{"connector_id": value})
	}
	if hasTunnel {
		if err := setMCPTunnelArgs(&mcp, t.Args); err != nil {
			return nil, err
		}
	} else {
		if auth := stringArg(t.Args, "authorization"); auth != "" {
			mcp.Authorization = param.NewOpt(auth)
		}
		if headers := stringMapArg(t.Args, "headers"); len(headers) > 0 {
			mcp.Headers = headers
		}
	}
	if desc := stringArg(t.Args, "serverDescription"); desc != "" {
		mcp.ServerDescription = param.NewOpt(desc)
	}
	if allowedTools, ok := mcpAllowedToolsArg(t.Args); ok {
		mcp.AllowedTools = allowedTools
	}
	if hasTunnel {
		requireApproval, err := mcpTunnelRequireApproval(t.Args)
		if err != nil {
			return nil, err
		}
		mcp.RequireApproval = requireApproval
	} else if requireApproval, ok := mcpRequireApprovalArg(t.Args); ok {
		mcp.RequireApproval = requireApproval
	} else {
		mcp.RequireApproval = responses.ToolMcpRequireApprovalUnionParam{
			OfMcpToolApprovalSetting: param.NewOpt("never"),
		}
	}
	return &mcp, nil
}

func setMCPTunnelArgs(mcp *responses.ToolMcpParam, args map[string]json.RawMessage) error {
	tunnelID, err := decodeHostedToolArg[string](args["tunnelId"], "mcp.tunnelId")
	if err != nil {
		return err
	}
	mcp.TunnelID = param.NewOpt(tunnelID)
	mcp.ServerLabel, err = decodeHostedToolArg[string](args["serverLabel"], "mcp.serverLabel")
	if err != nil {
		return err
	}
	if raw, ok := args["authorization"]; ok {
		auth, err := decodeHostedToolArg[string](raw, "mcp.authorization")
		if err != nil {
			return err
		}
		mcp.Authorization = param.NewOpt(auth)
	}
	if raw, ok := args["headers"]; ok {
		headers, err := decodeHostedToolArg[map[string]*string](raw, "mcp.headers")
		if err != nil {
			return err
		}
		mcp.Headers = make(map[string]string, len(headers))
		for key, value := range headers {
			if value == nil {
				return fmt.Errorf("openai: invalid mcp.headers")
			}
			mcp.Headers[key] = *value
		}
	}
	return nil
}

func shellTool(t provider.Tool) *responses.FunctionShellToolParam {
	sh := responses.FunctionShellToolParam{}
	if env, ok := shellEnvironmentArg(t.Args); ok {
		sh.Environment = env
	}
	return &sh
}

func toolSearchTool(t provider.Tool) *responses.ToolSearchToolParam {
	ts := responses.ToolSearchToolParam{}
	if desc := stringArg(t.Args, "description"); desc != "" {
		ts.Description = param.NewOpt(desc)
	}
	if execution := stringArg(t.Args, "execution"); execution != "" {
		ts.Execution = responses.ToolSearchToolExecution(execution)
	}
	if raw, ok := rawArg(t.Args, "parameters"); ok {
		var params map[string]any
		if err := json.Unmarshal(raw, &params); err == nil {
			ts.Parameters = params
		}
	}
	return &ts
}

func applyToolChoice(body *responses.ResponseNewParams, tc *provider.ToolChoice, tools []provider.Tool, mapping toolNameMapping) {
	if tc == nil {
		return
	}

	switch tc.Type {
	case provider.ToolChoiceAuto:
		body.ToolChoice = responses.ResponseNewParamsToolChoiceUnion{OfToolChoiceMode: param.NewOpt(responses.ToolChoiceOptionsAuto)}
	case provider.ToolChoiceNone:
		body.ToolChoice = responses.ResponseNewParamsToolChoiceUnion{OfToolChoiceMode: param.NewOpt(responses.ToolChoiceOptionsNone)}
	case provider.ToolChoiceRequired:
		body.ToolChoice = responses.ResponseNewParamsToolChoiceUnion{OfToolChoiceMode: param.NewOpt(responses.ToolChoiceOptionsRequired)}
	case provider.ToolChoiceTool:
		if customProviderToolChoice(tc.ToolName, tools) {
			body.ToolChoice = responses.ResponseNewParamsToolChoiceUnion{
				OfCustomTool: &responses.ToolChoiceCustomParam{Name: tc.ToolName},
			}
			return
		}
		resolvedToolName := mapping.toProviderToolName(tc.ToolName)
		if hostedToolType := hostedToolChoiceType(resolvedToolName); hostedToolType != "" {
			switch hostedToolType {
			case "programmatic_tool_calling":
				toolChoice := responses.NewResponseNewParamsToolChoiceSpecificProgrammaticToolCallingParam()
				body.ToolChoice = responses.ResponseNewParamsToolChoiceUnion{OfResponseNewsToolChoiceSpecificProgrammaticToolCallingParam: &toolChoice}
			case "apply_patch":
				toolChoice := responses.NewToolChoiceApplyPatchParam()
				body.ToolChoice = responses.ResponseNewParamsToolChoiceUnion{OfSpecificApplyPatchToolChoice: &toolChoice}
			default:
				body.ToolChoice = responses.ResponseNewParamsToolChoiceUnion{
					OfHostedTool: &responses.ToolChoiceTypesParam{Type: responses.ToolChoiceTypesType(hostedToolType)},
				}
			}
		} else {
			body.ToolChoice = responses.ResponseNewParamsToolChoiceUnion{
				OfFunctionTool: &responses.ToolChoiceFunctionParam{Name: resolvedToolName},
			}
		}
	}
}

// hostedToolChoiceType returns the hosted tool type for a named built-in tool,
// or "" if the name refers to a function tool.
func hostedToolChoiceType(name string) string {
	switch name {
	case "code_interpreter", "file_search", "image_generation", "web_search_preview", "web_search",
		"mcp", "apply_patch", "computer", "programmatic_tool_calling":
		return name
	default:
		return ""
	}
}

func customProviderToolChoice(name string, tools []provider.Tool) bool {
	for _, t := range tools {
		if t.Type == provider.ToolTypeProvider && t.ID == toolIDCustom && t.Name == name {
			return true
		}
	}
	return false
}

func rawArg(args map[string]json.RawMessage, key string) (json.RawMessage, bool) {
	if args == nil {
		return nil, false
	}
	raw, ok := args[key]
	return raw, ok
}

func stringArg(args map[string]json.RawMessage, key string) string {
	if args == nil {
		return ""
	}
	raw, ok := args[key]
	if !ok {
		return ""
	}
	var s string
	_ = json.Unmarshal(raw, &s)
	return s
}

func int64Arg(args map[string]json.RawMessage, key string) (int64, bool) {
	if args == nil {
		return 0, false
	}
	raw, ok := args[key]
	if !ok {
		return 0, false
	}
	var n int64
	if err := json.Unmarshal(raw, &n); err == nil {
		return n, true
	}
	var f float64
	if err := json.Unmarshal(raw, &f); err == nil {
		return int64(f), true
	}
	return 0, false
}

func boolArg(args map[string]json.RawMessage, key string) (bool, bool) {
	if args == nil {
		return false, false
	}
	raw, ok := args[key]
	if !ok {
		return false, false
	}
	var b bool
	if err := json.Unmarshal(raw, &b); err != nil {
		return false, false
	}
	return b, true
}

func float64Arg(args map[string]json.RawMessage, key string) (float64, bool) {
	if args == nil {
		return 0, false
	}
	raw, ok := args[key]
	if !ok {
		return 0, false
	}
	var f float64
	if err := json.Unmarshal(raw, &f); err != nil {
		return 0, false
	}
	return f, true
}

func stringMapArg(args map[string]json.RawMessage, key string) map[string]string {
	if args == nil {
		return nil
	}
	raw, ok := args[key]
	if !ok {
		return nil
	}
	var m map[string]string
	_ = json.Unmarshal(raw, &m)
	return m
}

func fileSearchRankingArg(args map[string]json.RawMessage) (responses.FileSearchToolRankingOptionsParam, bool) {
	raw, ok := rawArg(args, "ranking")
	if !ok {
		return responses.FileSearchToolRankingOptionsParam{}, false
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		return responses.FileSearchToolRankingOptionsParam{}, false
	}
	ranking := responses.FileSearchToolRankingOptionsParam{Ranker: stringArg(obj, "ranker")}
	if score, ok := float64Arg(obj, "scoreThreshold"); ok {
		ranking.ScoreThreshold = param.NewOpt(score)
	}
	return ranking, true
}

func userLocationArg[T any](args map[string]json.RawMessage) (T, bool) {
	var zero T
	raw, ok := rawArg(args, "userLocation")
	if !ok {
		return zero, false
	}
	var loc T
	if err := json.Unmarshal(raw, &loc); err != nil {
		return zero, false
	}
	return loc, true
}

func imageGenerationMaskArg(args map[string]json.RawMessage) (responses.ToolImageGenerationInputImageMaskParam, bool) {
	raw, ok := rawArg(args, "inputImageMask")
	if !ok {
		return responses.ToolImageGenerationInputImageMaskParam{}, false
	}
	var mask struct {
		FileID   string `json:"fileId"`
		ImageURL string `json:"imageUrl"`
	}
	if err := json.Unmarshal(raw, &mask); err != nil {
		return responses.ToolImageGenerationInputImageMaskParam{}, false
	}
	result := responses.ToolImageGenerationInputImageMaskParam{}
	if mask.FileID != "" {
		result.FileID = param.NewOpt(mask.FileID)
	}
	if mask.ImageURL != "" {
		result.ImageURL = param.NewOpt(mask.ImageURL)
	}
	return result, true
}

func mcpAllowedToolsArg(args map[string]json.RawMessage) (responses.ToolMcpAllowedToolsUnionParam, bool) {
	raw, ok := rawArg(args, "allowedTools")
	if !ok {
		return responses.ToolMcpAllowedToolsUnionParam{}, false
	}
	var names []string
	if err := json.Unmarshal(raw, &names); err == nil {
		return responses.ToolMcpAllowedToolsUnionParam{OfMcpAllowedTools: names}, true
	}
	var filter struct {
		ReadOnly  *bool    `json:"readOnly"`
		ToolNames []string `json:"toolNames"`
	}
	if err := json.Unmarshal(raw, &filter); err != nil {
		return responses.ToolMcpAllowedToolsUnionParam{}, false
	}
	paramFilter := responses.ToolMcpAllowedToolsMcpToolFilterParam{ToolNames: filter.ToolNames}
	if filter.ReadOnly != nil {
		paramFilter.ReadOnly = param.NewOpt(*filter.ReadOnly)
	}
	return responses.ToolMcpAllowedToolsUnionParam{OfMcpToolFilter: &paramFilter}, true
}

func mcpTunnelRequireApproval(args map[string]json.RawMessage) (responses.ToolMcpRequireApprovalUnionParam, error) {
	const path = "mcp.requireApproval"
	result := responses.ToolMcpRequireApprovalUnionParam{
		OfMcpToolApprovalSetting: param.NewOpt(string(responses.ToolMcpRequireApprovalMcpToolApprovalSettingNever)),
	}
	raw, supplied := args["requireApproval"]
	if !supplied {
		return result, nil
	}
	if setting, err := decodeHostedToolArg[responses.ToolMcpRequireApprovalMcpToolApprovalSetting](raw, path); err == nil {
		switch setting {
		case responses.ToolMcpRequireApprovalMcpToolApprovalSettingAlways, responses.ToolMcpRequireApprovalMcpToolApprovalSettingNever:
			result.OfMcpToolApprovalSetting = param.NewOpt(string(setting))
			return result, nil
		default:
			return responses.ToolMcpRequireApprovalUnionParam{}, fmt.Errorf("openai: invalid %s", path)
		}
	}
	fields, err := decodeHostedToolArg[map[string]json.RawMessage](raw, path)
	if err != nil {
		return responses.ToolMcpRequireApprovalUnionParam{}, err
	}
	never, supplied := fields["never"]
	if !supplied {
		return result, nil
	}
	filter, err := decodeHostedToolArg[map[string]json.RawMessage](never, path+".never")
	if err != nil {
		return responses.ToolMcpRequireApprovalUnionParam{}, err
	}
	wire := responses.ToolMcpRequireApprovalMcpToolApprovalFilterNeverParam{}
	if names, supplied := filter["toolNames"]; supplied {
		wire.ToolNames, err = hostedToolStringArray(names, path+".never.toolNames")
		if err != nil {
			return responses.ToolMcpRequireApprovalUnionParam{}, err
		}
	} else {
		wire = param.Override[responses.ToolMcpRequireApprovalMcpToolApprovalFilterNeverParam](json.RawMessage(`{}`))
	}
	return responses.ToolMcpRequireApprovalUnionParam{
		OfMcpToolApprovalFilter: &responses.ToolMcpRequireApprovalMcpToolApprovalFilterParam{Never: wire},
	}, nil
}

func mcpRequireApprovalArg(args map[string]json.RawMessage) (responses.ToolMcpRequireApprovalUnionParam, bool) {
	raw, ok := rawArg(args, "requireApproval")
	if !ok {
		return responses.ToolMcpRequireApprovalUnionParam{}, false
	}
	var setting string
	if err := json.Unmarshal(raw, &setting); err == nil {
		return responses.ToolMcpRequireApprovalUnionParam{OfMcpToolApprovalSetting: param.NewOpt(setting)}, true
	}
	var filter struct {
		Always *struct {
			ReadOnly  *bool    `json:"readOnly"`
			ToolNames []string `json:"toolNames"`
		} `json:"always"`
		Never *struct {
			ReadOnly  *bool    `json:"readOnly"`
			ToolNames []string `json:"toolNames"`
		} `json:"never"`
	}
	if err := json.Unmarshal(raw, &filter); err != nil {
		return responses.ToolMcpRequireApprovalUnionParam{}, false
	}
	paramFilter := responses.ToolMcpRequireApprovalMcpToolApprovalFilterParam{}
	if filter.Always != nil {
		always := responses.ToolMcpRequireApprovalMcpToolApprovalFilterAlwaysParam{ToolNames: filter.Always.ToolNames}
		if filter.Always.ReadOnly != nil {
			always.ReadOnly = param.NewOpt(*filter.Always.ReadOnly)
		}
		paramFilter.Always = always
	}
	if filter.Never != nil {
		never := responses.ToolMcpRequireApprovalMcpToolApprovalFilterNeverParam{ToolNames: filter.Never.ToolNames}
		if filter.Never.ReadOnly != nil {
			never.ReadOnly = param.NewOpt(*filter.Never.ReadOnly)
		}
		paramFilter.Never = never
	}
	return responses.ToolMcpRequireApprovalUnionParam{OfMcpToolApprovalFilter: &paramFilter}, true
}

func shellEnvironmentType(args map[string]json.RawMessage) string {
	raw, ok := rawArg(args, "environment")
	if !ok {
		return ""
	}
	var env struct {
		Type string `json:"type"`
	}
	_ = json.Unmarshal(raw, &env)
	return env.Type
}

func shellEnvironmentArg(args map[string]json.RawMessage) (responses.FunctionShellToolEnvironmentUnionParam, bool) {
	raw, ok := rawArg(args, "environment")
	if !ok {
		return responses.FunctionShellToolEnvironmentUnionParam{}, false
	}
	var env struct {
		Type          string                      `json:"type"`
		FileIDs       []string                    `json:"fileIds"`
		MemoryLimit   string                      `json:"memoryLimit"`
		ContainerID   string                      `json:"containerId"`
		NetworkPolicy *shellNetworkPolicyArg      `json:"networkPolicy"`
		Skills        []responses.LocalSkillParam `json:"skills"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return responses.FunctionShellToolEnvironmentUnionParam{}, false
	}

	switch env.Type {
	case "containerAuto":
		container := responses.ContainerAutoParam{
			FileIDs:     env.FileIDs,
			MemoryLimit: responses.ContainerAutoMemoryLimit(env.MemoryLimit),
		}
		if env.NetworkPolicy != nil {
			container.NetworkPolicy = containerNetworkPolicyArg(*env.NetworkPolicy)
		}
		return responses.FunctionShellToolEnvironmentUnionParam{OfContainerAuto: &container}, true
	case "containerReference":
		return responses.FunctionShellToolEnvironmentUnionParam{
			OfContainerReference: &responses.ContainerReferenceParam{ContainerID: env.ContainerID},
		}, true
	default:
		return responses.FunctionShellToolEnvironmentUnionParam{
			OfLocal: &responses.LocalEnvironmentParam{Skills: env.Skills},
		}, true
	}
}

func containerNetworkPolicyArg(policy shellNetworkPolicyArg) responses.ContainerAutoNetworkPolicyUnionParam {
	if policy.Type == "disabled" {
		disabled := responses.NewContainerNetworkPolicyDisabledParam()
		return responses.ContainerAutoNetworkPolicyUnionParam{OfDisabled: &disabled}
	}
	allowlist := responses.ContainerNetworkPolicyAllowlistParam{AllowedDomains: policy.AllowedDomains}
	for _, secret := range policy.DomainSecrets {
		allowlist.DomainSecrets = append(allowlist.DomainSecrets, responses.ContainerNetworkPolicyDomainSecretParam{
			Domain: secret.Domain,
			Name:   secret.Name,
			Value:  secret.Value,
		})
	}
	return responses.ContainerAutoNetworkPolicyUnionParam{OfAllowlist: &allowlist}
}

func stringSliceArg(args map[string]json.RawMessage, key string) []string {
	values, _ := stringSliceArgPresent(args, key)
	return values
}

func stringSliceArgPresent(args map[string]json.RawMessage, key string) ([]string, bool) {
	if args == nil {
		return nil, false
	}
	raw, ok := args[key]
	if !ok {
		return nil, false
	}
	var values []string
	if err := json.Unmarshal(raw, &values); err != nil {
		return nil, false
	}
	if values == nil {
		values = []string{}
	}
	return values, true
}
