package anthropic

import (
	"fmt"
	"math"

	"github.com/grafana/ai-sdk/provider"
)

type reasoningConfig struct {
	thinking *ThinkingConfig
	effort   string
}

var effortMap = map[provider.ReasoningEffort]string{
	provider.ReasoningMinimal: "low",
	provider.ReasoningLow:     "low",
	provider.ReasoningMedium:  "medium",
	provider.ReasoningHigh:    "high",
	provider.ReasoningXHigh:   "high",
	provider.ReasoningMax:     "max",
}

var budgetPercentages = map[provider.ReasoningEffort]float64{
	provider.ReasoningMinimal: 0.02,
	provider.ReasoningLow:     0.10,
	provider.ReasoningMedium:  0.30,
	provider.ReasoningHigh:    0.60,
	provider.ReasoningXHigh:   0.90,
	provider.ReasoningMax:     0.95,
}

const minReasoningBudget = 1024

func resolveReasoningConfig(modelID string, reasoning provider.ReasoningEffort, caps modelCapabilities, warnings *[]provider.Warning) *reasoningConfig {
	if reasoning == provider.ReasoningNone {
		switch {
		case caps.supportsBetweenToolsThinking:
			*warnings = append(*warnings, provider.Warning{
				Type:    provider.WarnCompatibility,
				Feature: "reasoning",
				Details: fmt.Sprintf("reasoning 'none' is not supported by %s; thinking cannot be disabled. Using 'between_tools' thinking, the lowest thinking setting, instead.", modelID),
			})
			return &reasoningConfig{thinking: &ThinkingConfig{Type: ThinkingBetweenTools}}
		case caps.rejectsThinkingDisabled:
			*warnings = append(*warnings, provider.Warning{
				Type:    provider.WarnCompatibility,
				Feature: "reasoning",
				Details: fmt.Sprintf("reasoning 'none' is not supported by %s; it always uses adaptive thinking. Using effort 'low' to minimize thinking instead.", modelID),
			})
			return &reasoningConfig{effort: "low"}
		default:
			return &reasoningConfig{thinking: &ThinkingConfig{Type: ThinkingDisabled}}
		}
	}

	if caps.supportsAdaptiveThinking {
		effort := mapReasoningToEffort(reasoning, caps.supportsXHighEffort, warnings)
		if effort == "" {
			return nil
		}
		return &reasoningConfig{
			thinking: &ThinkingConfig{Type: ThinkingAdaptive, Display: ThinkingDisplaySummarized},
			effort:   effort,
		}
	}

	budget := mapReasoningToBudget(reasoning, caps.maxOutputTokens, warnings)
	if budget < 0 {
		return nil
	}
	return &reasoningConfig{
		thinking: &ThinkingConfig{Type: ThinkingEnabled, BudgetTokens: budget},
	}
}

func mapReasoningToEffort(reasoning provider.ReasoningEffort, supportsXHighEffort bool, warnings *[]provider.Warning) string {
	mapped, ok := effortMap[reasoning]
	if !ok {
		*warnings = append(*warnings, provider.Warning{
			Type:    provider.WarnUnsupported,
			Feature: "reasoning",
			Details: fmt.Sprintf("reasoning %q is not supported by this model.", reasoning),
		})
		return ""
	}
	if reasoning == provider.ReasoningXHigh && supportsXHighEffort {
		mapped = string(provider.ReasoningXHigh)
	}

	if mapped != string(reasoning) {
		*warnings = append(*warnings, provider.Warning{
			Type:    provider.WarnCompatibility,
			Feature: "reasoning",
			Details: fmt.Sprintf("reasoning %q is not directly supported by this model. mapped to effort %q.", reasoning, mapped),
		})
	}

	return mapped
}

func mapReasoningToBudget(reasoning provider.ReasoningEffort, maxOutputTokens int, warnings *[]provider.Warning) int {
	pct, ok := budgetPercentages[reasoning]
	if !ok {
		*warnings = append(*warnings, provider.Warning{
			Type:    provider.WarnUnsupported,
			Feature: "reasoning",
			Details: fmt.Sprintf("reasoning %q is not supported by this model.", reasoning),
		})
		return -1
	}

	budget := int(math.Round(float64(maxOutputTokens) * pct))
	if budget < minReasoningBudget {
		budget = minReasoningBudget
	}
	if budget > maxOutputTokens {
		budget = maxOutputTokens
	}
	return budget
}
