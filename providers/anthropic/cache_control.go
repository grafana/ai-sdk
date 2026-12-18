package anthropic

import (
	"encoding/json"
	"fmt"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/grafana/ai-sdk/provider"
)

const maxCacheBreakpoints = 4

type cacheControlValidator struct {
	breakpoints int
	warnings    []provider.Warning
}

func (v *cacheControlValidator) getCacheControl(opts provider.ProviderOptions, canCache bool, context string) anthropic.BetaCacheControlEphemeralParam {
	cc := extractCacheControl(opts)
	if cc == nil {
		return anthropic.BetaCacheControlEphemeralParam{}
	}

	if !canCache {
		v.warnings = append(v.warnings, provider.Warning{
			Type:    provider.WarnUnsupported,
			Feature: "cache_control on non-cacheable context",
			Details: fmt.Sprintf("cache_control cannot be set on %s. It will be ignored.", context),
		})
		return anthropic.BetaCacheControlEphemeralParam{}
	}

	v.breakpoints++
	if v.breakpoints > maxCacheBreakpoints {
		v.warnings = append(v.warnings, provider.Warning{
			Type:    provider.WarnUnsupported,
			Feature: "cacheControl breakpoint limit",
			Details: fmt.Sprintf("Maximum %d cache breakpoints exceeded (found %d). This breakpoint will be ignored.", maxCacheBreakpoints, v.breakpoints),
		})
		return anthropic.BetaCacheControlEphemeralParam{}
	}

	param := anthropic.NewBetaCacheControlEphemeralParam()
	switch cc.TTL {
	case "5m":
		param.TTL = anthropic.BetaCacheControlEphemeralTTLTTL5m
	case "1h":
		param.TTL = anthropic.BetaCacheControlEphemeralTTLTTL1h
	}
	return param
}

func (v *cacheControlValidator) resolveCacheControl(partOpts, msgOpts provider.ProviderOptions, isLast, canCache bool, context string) anthropic.BetaCacheControlEphemeralParam {
	if extractCacheControl(partOpts) != nil {
		return v.getCacheControl(partOpts, canCache, context)
	}
	if isLast {
		return v.getCacheControl(msgOpts, canCache, context)
	}
	return anthropic.BetaCacheControlEphemeralParam{}
}

func (v *cacheControlValidator) resolveToolResultCacheControl(p provider.ContentPart, msgOpts provider.ProviderOptions, isLast bool) anthropic.BetaCacheControlEphemeralParam {
	if extractCacheControl(p.ProviderOptions) != nil {
		return v.getCacheControl(p.ProviderOptions, true, "")
	}
	return v.resolveCacheControl(toolResultOutputProviderOptions(p.Output), msgOpts, isLast, true, "")
}

func toolResultOutputProviderOptions(output *provider.ToolResultOutput) provider.ProviderOptions {
	if output == nil {
		return nil
	}
	if output.ProviderOptions != nil || output.Type != provider.ToolOutputContent {
		return output.ProviderOptions
	}
	for _, entry := range output.Content {
		if entry.ProviderOptions != nil {
			return entry.ProviderOptions
		}
	}
	return nil
}

type cacheControlConfig struct {
	Type string `json:"type"`
	TTL  string `json:"ttl,omitempty"`
}

func extractCacheControl(opts provider.ProviderOptions) *cacheControlConfig {
	if opts == nil {
		return nil
	}
	opt, ok := opts["anthropic"]
	if !ok {
		return nil
	}
	switch v := opt.(type) {
	case AnthropicCacheControl:
		return &cacheControlConfig{Type: v.CacheType, TTL: v.TTL}
	case AnthropicToolOptions:
		if v.CacheControl != nil {
			return &cacheControlConfig{Type: v.CacheControl.Type, TTL: v.CacheControl.TTL}
		}
		return nil
	case AnthropicSystemMessageOptions:
		if v.CacheControl != nil {
			return &cacheControlConfig{Type: v.CacheControl.Type, TTL: v.CacheControl.TTL}
		}
		return nil
	case provider.RawProviderOption:
		var data struct {
			CacheControl *cacheControlConfig `json:"cacheControl,omitempty"`
			CacheCtrl    *cacheControlConfig `json:"cache_control,omitempty"`
		}
		if json.Unmarshal(v.Raw, &data) != nil {
			return nil
		}
		if data.CacheControl != nil {
			return data.CacheControl
		}
		return data.CacheCtrl
	default:
		return nil
	}
}
