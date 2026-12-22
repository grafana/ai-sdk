package anthropic

import (
	"encoding/json"
	"fmt"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/packages/param"
	"github.com/grafana/ai-sdk/provider"
)

const (
	fastModeBeta        = "fast-mode-2026-02-01"
	thinkingUpdatesBeta = "thinking-display-updates-2026-08-18"
	thinkingBindingBeta = "thinking-binding-controls-2026-08-01"
)

func validateRequestControls(opts AnthropicOptions, raw json.RawMessage) error {
	if err := validateRawRequestControls(raw, opts.Thinking); err != nil {
		return err
	}
	if c := opts.CacheControl; c != nil {
		if c.Type != "ephemeral" {
			return fmt.Errorf("cacheControl.type must be %q", "ephemeral")
		}
		switch c.TTL {
		case "", "5m", "1h":
		default:
			return fmt.Errorf("invalid cacheControl.ttl %q", c.TTL)
		}
	}
	if v := opts.Speed; v != nil && *v != InferenceSpeedFast && *v != InferenceSpeedStandard {
		return fmt.Errorf("invalid speed %q", *v)
	}
	if v := opts.ServiceTier; v != nil {
		switch *v {
		case ServiceTierAuto, ServiceTierStandardOnly, ServiceTierStandard, ServiceTierPriority:
		default:
			return fmt.Errorf("invalid serviceTier %q", *v)
		}
	}
	if v := opts.InferenceGeo; v != nil && *v != InferenceGeoGlobal && *v != InferenceGeoUS {
		return fmt.Errorf("invalid inferenceGeo %q", *v)
	}
	if t := opts.Thinking; t != nil {
		switch t.Type {
		case ThinkingAdaptive:
			switch t.Display {
			case "", ThinkingDisplaySummarized, ThinkingDisplayOmitted, ThinkingDisplayUpdates:
			default:
				return fmt.Errorf("invalid thinking.display %q", t.Display)
			}
		case "":
			if t.BlockBinding == nil {
				return fmt.Errorf("thinking requires a type or blockBinding")
			}
		case ThinkingEnabled, ThinkingDisabled, ThinkingBetweenTools:
			return nil
		default:
			return fmt.Errorf("invalid thinking.type %q", t.Type)
		}
		if b := t.BlockBinding; b != nil {
			switch b.PrefixMismatchBehavior {
			case ThinkingPrefixMismatchError, ThinkingPrefixMismatchDropBlock:
			default:
				return fmt.Errorf("invalid thinking.blockBinding.prefixMismatchBehavior %q", b.PrefixMismatchBehavior)
			}
		}
	}
	return nil
}

func validateRawRequestControls(raw json.RawMessage, thinking *ThinkingConfig) error {
	if len(raw) == 0 {
		return nil
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return err
	}
	for _, key := range []string{"sendReasoning", "cacheControl", "metadata", "speed", "serviceTier", "inferenceGeo", "thinking"} {
		if value := fields[key]; value != nil && isJSONNullOrAbsent(value) {
			return fmt.Errorf("%s must not be null", key)
		}
	}

	checkObject := func(key string, rejectEmpty, rejectNull []string) error {
		value, ok := fields[key]
		if !ok {
			return nil
		}
		var members map[string]json.RawMessage
		if err := json.Unmarshal(value, &members); err != nil {
			return fmt.Errorf("decoding %s: %w", key, err)
		}
		for _, name := range rejectEmpty {
			if raw := members[name]; raw != nil && (isJSONNullOrAbsent(raw) || string(raw) == `""`) {
				return fmt.Errorf("%s.%s must not be empty or null", key, name)
			}
		}
		for _, name := range rejectNull {
			if raw := members[name]; raw != nil && isJSONNullOrAbsent(raw) {
				return fmt.Errorf("%s.%s must not be null", key, name)
			}
		}
		return nil
	}
	if err := checkObject("cacheControl", []string{"ttl"}, nil); err != nil {
		return err
	}
	if err := checkObject("metadata", nil, []string{"userId"}); err != nil {
		return err
	}
	if thinking == nil {
		return nil
	}
	switch thinking.Type {
	case ThinkingAdaptive:
		return checkObject("thinking", []string{"type", "display"}, []string{"blockBinding"})
	case "":
		return checkObject("thinking", []string{"type"}, []string{"blockBinding"})
	default:
		return nil
	}
}

func resolveServiceTierOption(tier *ServiceTier, caps providerCapabilities, warnings *[]provider.Warning) *ServiceTier {
	if tier == nil || caps.allowCompatibleServiceTiers || *tier == ServiceTierAuto || *tier == ServiceTierStandardOnly {
		return tier
	}
	*warnings = append(*warnings, provider.Warning{
		Type:    provider.WarnUnsupported,
		Feature: "serviceTier",
		Details: fmt.Sprintf("serviceTier %q is not supported by anthropic. Use %q or %q.", *tier, ServiceTierAuto, ServiceTierStandardOnly),
	})
	return nil
}

func applyRequestControls(p *anthropic.BetaMessageNewParams, opts AnthropicOptions) {
	if c := opts.CacheControl; c != nil {
		p.CacheControl = anthropic.NewBetaCacheControlEphemeralParam()
		p.CacheControl.TTL = anthropic.BetaCacheControlEphemeralTTL(c.TTL)
	}
	if m := opts.Metadata; m != nil && m.UserID != nil {
		p.Metadata.UserID = anthropic.String(*m.UserID)
	}
	if v := opts.Speed; v != nil {
		p.Speed = anthropic.BetaMessageNewParamsSpeed(*v)
		if *v == InferenceSpeedFast {
			p.Betas = appendBetaUnique(p.Betas, fastModeBeta)
		}
	}
	if v := opts.ServiceTier; v != nil {
		p.ServiceTier = anthropic.BetaMessageNewParamsServiceTier(*v)
	}
	if v := opts.InferenceGeo; v != nil {
		p.InferenceGeo = anthropic.String(string(*v))
	}
}

func applyThinkingOption(p *anthropic.BetaMessageNewParams, thinking *ThinkingConfig) {
	if thinking == nil {
		return
	}

	var binding anthropic.BetaThinkingBlockBindingParam
	if thinking.BlockBinding != nil && (thinking.Type == "" || thinking.Type == ThinkingAdaptive) {
		binding.PrefixMismatchBehavior = anthropic.BetaThinkingPrefixMismatchBehavior(thinking.BlockBinding.PrefixMismatchBehavior)
		p.Betas = appendBetaUnique(p.Betas, thinkingBindingBeta)
	}
	switch thinking.Type {
	case ThinkingEnabled:
		p.Thinking = anthropic.BetaThinkingConfigParamUnion{
			OfEnabled: &anthropic.BetaThinkingConfigEnabledParam{
				BudgetTokens: int64(thinking.BudgetTokens),
			},
		}
	case ThinkingDisabled:
		p.Thinking = anthropic.BetaThinkingConfigParamUnion{
			OfDisabled: &anthropic.BetaThinkingConfigDisabledParam{},
		}
	case ThinkingBetweenTools:
		p.Thinking = anthropic.BetaThinkingConfigParamUnion{
			OfBetweenTools: &anthropic.BetaThinkingConfigBetweenToolsParam{},
		}
	case ThinkingAdaptive:
		p.Thinking = anthropic.BetaThinkingConfigParamUnion{
			OfAdaptive: &anthropic.BetaThinkingConfigAdaptiveParam{
				Display:      anthropic.BetaThinkingConfigAdaptiveDisplay(thinking.Display),
				BlockBinding: binding,
			},
		}
		if thinking.Display == ThinkingDisplayUpdates {
			p.Betas = appendBetaUnique(p.Betas, thinkingUpdatesBeta)
		}
	case "":
		p.Thinking = param.Override[anthropic.BetaThinkingConfigParamUnion](struct {
			BlockBinding anthropic.BetaThinkingBlockBindingParam `json:"block_binding"`
		}{BlockBinding: binding})
	}
}
