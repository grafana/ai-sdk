package anthropic

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/packages/param"
	"github.com/grafana/ai-sdk/provider"
)

const dynamicWebToolBeta = "code-execution-web-tools-2026-02-09"

type webToolResponseInclusion string

const (
	webToolResponseFull     webToolResponseInclusion = "full"
	webToolResponseExcluded webToolResponseInclusion = "excluded"
)

type webToolLimits struct {
	maxUses                        param.Opt[int64]
	allowedDomains, blockedDomains []string
	allowedCallers                 []string
}

type webSearchArgs struct {
	webToolLimits
	location          anthropic.BetaUserLocationParam
	responseInclusion webToolResponseInclusion
}

type webFetchArgs struct {
	webToolLimits
	maxContentTokens  param.Opt[int64]
	citations         anthropic.BetaCitationsConfigParam
	useCache          param.Opt[bool]
	responseInclusion webToolResponseInclusion
}

func convertWebTool(tool provider.Tool) (anthropic.BetaToolUnionParam, []string, error) {
	switch tool.ID {
	case "anthropic.web_search_20250305", "anthropic.web_search_20260209", "anthropic.web_search_20260318":
		a, err := decodeWebSearchArgs(tool.Args, tool.ID == "anthropic.web_search_20260318")
		if err != nil {
			return anthropic.BetaToolUnionParam{}, nil, err
		}
		switch tool.ID {
		case "anthropic.web_search_20250305":
			return anthropic.BetaToolUnionParam{OfWebSearchTool20250305: &anthropic.BetaWebSearchTool20250305Param{
				AllowedCallers: a.allowedCallers, MaxUses: a.maxUses, AllowedDomains: a.allowedDomains, BlockedDomains: a.blockedDomains, UserLocation: a.location,
			}}, nil, nil
		case "anthropic.web_search_20260209":
			return anthropic.BetaToolUnionParam{OfWebSearchTool20260209: &anthropic.BetaWebSearchTool20260209Param{
				AllowedCallers: a.allowedCallers, MaxUses: a.maxUses, AllowedDomains: a.allowedDomains, BlockedDomains: a.blockedDomains, UserLocation: a.location,
			}}, []string{dynamicWebToolBeta}, nil
		default:
			return anthropic.BetaToolUnionParam{OfWebSearchTool20260318: &anthropic.BetaWebSearchTool20260318Param{
				AllowedCallers: a.allowedCallers, MaxUses: a.maxUses, AllowedDomains: a.allowedDomains, BlockedDomains: a.blockedDomains, UserLocation: a.location,
				ResponseInclusion: anthropic.BetaWebSearchTool20260318ResponseInclusion(a.responseInclusion),
			}}, nil, nil
		}
	case "anthropic.web_fetch_20250910", "anthropic.web_fetch_20260209", "anthropic.web_fetch_20260318":
		a, err := decodeWebFetchArgs(tool.Args, tool.ID == "anthropic.web_fetch_20260318")
		if err != nil {
			return anthropic.BetaToolUnionParam{}, nil, err
		}
		switch tool.ID {
		case "anthropic.web_fetch_20250910":
			return anthropic.BetaToolUnionParam{OfWebFetchTool20250910: &anthropic.BetaWebFetchTool20250910Param{
				AllowedCallers: a.allowedCallers, MaxUses: a.maxUses, AllowedDomains: a.allowedDomains, BlockedDomains: a.blockedDomains,
				MaxContentTokens: a.maxContentTokens, Citations: a.citations,
			}}, []string{"web-fetch-2025-09-10"}, nil
		case "anthropic.web_fetch_20260209":
			return anthropic.BetaToolUnionParam{OfWebFetchTool20260209: &anthropic.BetaWebFetchTool20260209Param{
				AllowedCallers: a.allowedCallers, MaxUses: a.maxUses, AllowedDomains: a.allowedDomains, BlockedDomains: a.blockedDomains,
				MaxContentTokens: a.maxContentTokens, Citations: a.citations,
			}}, []string{dynamicWebToolBeta}, nil
		default:
			return anthropic.BetaToolUnionParam{OfWebFetchTool20260318: &anthropic.BetaWebFetchTool20260318Param{
				AllowedCallers: a.allowedCallers, MaxUses: a.maxUses, AllowedDomains: a.allowedDomains, BlockedDomains: a.blockedDomains,
				MaxContentTokens: a.maxContentTokens, Citations: a.citations,
				UseCache: a.useCache, ResponseInclusion: anthropic.BetaWebFetchTool20260318ResponseInclusion(a.responseInclusion),
			}}, nil, nil
		}
	default:
		return anthropic.BetaToolUnionParam{}, nil, nil
	}
}

func decodeWebSearchArgs(fields map[string]json.RawMessage, latest bool) (webSearchArgs, error) {
	var err error
	args := webSearchArgs{webToolLimits: decodeWebToolLimits(fields, &err)}
	if raw := readWebToolArg[map[string]json.RawMessage](fields, "userLocation", "userLocation.type must be approximate", &err); raw != nil {
		t := readWebToolArg[string](*raw, "type", "userLocation.type must be approximate", &err)
		if t == nil || *t != "approximate" {
			return args, errors.New("userLocation.type must be approximate")
		}
		args.location = anthropic.BetaUserLocationParam{
			Type:     "approximate",
			City:     webToolOpt(readWebToolArg[string](*raw, "city", "userLocation.city must be a string", &err)),
			Region:   webToolOpt(readWebToolArg[string](*raw, "region", "userLocation.region must be a string", &err)),
			Country:  webToolOpt(readWebToolArg[string](*raw, "country", "userLocation.country must be a string", &err)),
			Timezone: webToolOpt(readWebToolArg[string](*raw, "timezone", "userLocation.timezone must be a string", &err)),
		}
	}
	if latest {
		args.responseInclusion = decodeWebToolResponseInclusion(fields, &err)
	}
	return args, err
}

func decodeWebFetchArgs(fields map[string]json.RawMessage, latest bool) (webFetchArgs, error) {
	var err error
	args := webFetchArgs{webToolLimits: decodeWebToolLimits(fields, &err)}
	args.maxContentTokens = decodeWebToolNumber(fields, "maxContentTokens", &err)
	if raw := readWebToolArg[map[string]json.RawMessage](fields, "citations", "citations.enabled must be a boolean", &err); raw != nil {
		enabled := readWebToolArg[bool](*raw, "enabled", "citations.enabled must be a boolean", &err)
		if enabled == nil {
			return args, errors.New("citations.enabled must be a boolean")
		}
		args.citations.Enabled = anthropic.Bool(*enabled)
	}
	if latest {
		args.useCache = webToolOpt(readWebToolArg[bool](fields, "useCache", "useCache must be a boolean", &err))
		args.responseInclusion = decodeWebToolResponseInclusion(fields, &err)
	}
	return args, err
}

func decodeWebToolLimits(fields map[string]json.RawMessage, err *error) webToolLimits {
	return webToolLimits{
		maxUses:        decodeWebToolNumber(fields, "maxUses", err),
		allowedCallers: decodeWebToolCallers(fields, err),
		allowedDomains: decodeWebToolDomains(fields, "allowedDomains", err),
		blockedDomains: decodeWebToolDomains(fields, "blockedDomains", err),
	}
}

func readWebToolArg[T any](fields map[string]json.RawMessage, key, message string, err *error) *T {
	raw, ok := fields[key]
	if !ok || *err != nil {
		return nil
	}
	var value *T
	if decodeErr := json.Unmarshal(raw, &value); decodeErr != nil || value == nil {
		*err = errors.New(message)
		return nil
	}
	return value
}

func decodeWebToolNumber(fields map[string]json.RawMessage, key string, err *error) param.Opt[int64] {
	if readWebToolArg[float64](fields, key, key+" must be a number", err) != nil {
		var n int64
		if json.Unmarshal(fields[key], &n) == nil {
			return anthropic.Int(n)
		}
	}
	return param.Opt[int64]{}
}

func decodeWebToolDomains(fields map[string]json.RawMessage, key string, err *error) []string {
	values := readWebToolArg[[]*string](fields, key, key+" must be a string array", err)
	if values == nil {
		return nil
	}
	domains := make([]string, 0, len(*values))
	for _, value := range *values {
		if value == nil {
			*err = fmt.Errorf("%s must be a string array", key)
			return nil
		}
		domains = append(domains, *value)
	}
	return domains
}

func decodeWebToolResponseInclusion(fields map[string]json.RawMessage, err *error) webToolResponseInclusion {
	const message = "responseInclusion must be full or excluded"
	if value := readWebToolArg[webToolResponseInclusion](fields, "responseInclusion", message, err); value != nil {
		if *value == webToolResponseFull || *value == webToolResponseExcluded {
			return *value
		}
		*err = errors.New(message)
	}
	return ""
}

func webToolOpt[T comparable](value *T) param.Opt[T] {
	if value == nil {
		return param.Opt[T]{}
	}
	return anthropic.Opt(*value)
}

func decodeWebToolCallers(fields map[string]json.RawMessage, err *error) []string {
	callers := decodeWebToolDomains(fields, "allowedCallers", err)
	for _, caller := range callers {
		switch caller {
		case "direct", "code_execution_20250825", "code_execution_20260120":
		default:
			*err = errors.New("allowedCallers must contain direct, code_execution_20250825 or code_execution_20260120")
			return nil
		}
	}
	return callers
}
