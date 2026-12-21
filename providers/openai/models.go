package openai

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// modelCapabilities describes capability flags for an OpenAI model, mirroring
// upstream getOpenAILanguageModelCapabilities.
type modelCapabilities struct {
	isReasoningModel               bool
	systemMessageMode              string // "system" or "developer"
	supportsFlexProcessing         bool
	supportsPriorityProcessing     bool
	supportsNonReasoningParameters bool
	logprobsRequireNonReasoning    bool
	supportsConfigurationUpdate    bool
	supportsAsyncToolCalling       bool
	supportsPromptCacheRetention   bool
	supportedReasoningEfforts      []string
}

var (
	oSeriesModelPattern = regexp.MustCompile(`^o(\d+)(?:-|$)`)
	gptModelPattern     = regexp.MustCompile(`^gpt-(\d+)(?:\.(\d+))?(?:-(.+))?$`)
	datedModelPattern   = regexp.MustCompile(`-\d{4}-\d{2}-\d{2}$`)
)

type gptVersion struct {
	major   int
	minor   *int
	variant string
}

// getModelCapabilities returns capability flags using anchored OpenAI model
// family parsing and endpoint-specific overrides.
func getModelCapabilities(modelID string) modelCapabilities {
	if canonicalID, ok := strings.CutPrefix(modelID, "openai."); ok {
		return getBedrockMantleModelCapabilities(canonicalID)
	}
	return getOpenAIModelCapabilities(modelID)
}

func getBedrockMantleModelCapabilities(modelID string) modelCapabilities {
	_, hasOSeriesVersion := parseOSeriesVersion(modelID)
	gpt, hasGPTVersion := parseGPTVersion(modelID)
	isGPTChat := hasGPTVersion && gpt.minor == nil && strings.HasPrefix(gpt.variant, "chat")
	isReasoning := hasOSeriesVersion || (hasGPTVersion && gpt.major >= 5 && !isGPTChat)
	mode := "system"
	if isReasoning {
		mode = "developer"
	}
	return modelCapabilities{
		isReasoningModel:             isReasoning,
		systemMessageMode:            mode,
		supportsPromptCacheRetention: true,
	}
}

func getOpenAIModelCapabilities(modelID string) modelCapabilities {
	for _, id := range []string{modelID, datedModelPattern.ReplaceAllString(modelID, "")} {
		if base, ok := openaiDatedModelAliases[id]; ok {
			id = base
		}
		if caps, ok := openaiModelCatalog[id]; ok {
			return caps
		}
	}
	if isUnlistedReasoningModelID(modelID) {
		return modelCapabilities{
			isReasoningModel:            true,
			systemMessageMode:           "developer",
			supportsFlexProcessing:      true,
			supportsPriorityProcessing:  true,
			logprobsRequireNonReasoning: true,
			supportsConfigurationUpdate: true,
			supportsAsyncToolCalling:    true,
			supportedReasoningEfforts:   []string{"low", "medium", "high", "xhigh", "max"},
		}
	}
	return modelCapabilities{systemMessageMode: "system", supportsPromptCacheRetention: true}
}

func isUnlistedReasoningModelID(modelID string) bool {
	if oSeriesModelPattern.MatchString(modelID) {
		return true
	}
	gpt := gptModelPattern.FindStringSubmatch(modelID)
	if gpt == nil || (gpt[2] == "" && strings.HasPrefix(gpt[3], "chat")) {
		return false
	}
	major := strings.TrimLeft(gpt[1], "0")
	return len(major) > 1 || (len(major) == 1 && major[0] >= '5')
}

func parseOSeriesVersion(modelID string) (int, bool) {
	match := oSeriesModelPattern.FindStringSubmatch(modelID)
	if match == nil {
		return 0, false
	}
	version, err := strconv.Atoi(match[1])
	return version, err == nil
}

func parseGPTVersion(modelID string) (gptVersion, bool) {
	match := gptModelPattern.FindStringSubmatch(modelID)
	if match == nil {
		return gptVersion{}, false
	}
	major, err := strconv.Atoi(match[1])
	if err != nil {
		return gptVersion{}, false
	}
	version := gptVersion{major: major, variant: match[3]}
	if match[2] != "" {
		minor, err := strconv.Atoi(match[2])
		if err != nil {
			return gptVersion{}, false
		}
		version.minor = &minor
	}
	return version, true
}

// knownResponsesModelIDs lists the OpenAI Responses model ids from upstream
// @ai-sdk/openai's OpenAIResponsesModelId union and openaiResponsesModelIds
// const. The list is advisory; NewResponses accepts any string.
var knownResponsesModelIDs = []string{
	"gpt-3.5-turbo",
	"gpt-3.5-turbo-0125",
	"gpt-3.5-turbo-1106",
	"gpt-4.1",
	"gpt-4.1-2025-04-14",
	"gpt-4.1-mini",
	"gpt-4.1-mini-2025-04-14",
	"gpt-4.1-nano",
	"gpt-4.1-nano-2025-04-14",
	"gpt-4o",
	"gpt-4o-2024-05-13",
	"gpt-4o-2024-08-06",
	"gpt-4o-2024-11-20",
	"gpt-4o-mini",
	"gpt-4o-mini-2024-07-18",
	"gpt-5",
	"gpt-5-2025-08-07",
	"gpt-5-chat-latest",
	"gpt-5-codex",
	"gpt-5-mini",
	"gpt-5-mini-2025-08-07",
	"gpt-5-nano",
	"gpt-5-nano-2025-08-07",
	"gpt-5-pro",
	"gpt-5-pro-2025-10-06",
	"gpt-5.1",
	"gpt-5.1-2025-11-13",
	"gpt-5.1-chat-latest",
	"gpt-5.1-codex",
	"gpt-5.1-codex-max",
	"gpt-5.1-codex-mini",
	"gpt-5.2",
	"gpt-5.2-2025-12-11",
	"gpt-5.2-chat-latest",
	"gpt-5.2-codex",
	"gpt-5.2-pro",
	"gpt-5.2-pro-2025-12-11",
	"gpt-5.3-chat-latest",
	"gpt-5.3-codex",
	"gpt-5.4",
	"gpt-5.4-2026-03-05",
	"gpt-5.4-mini",
	"gpt-5.4-mini-2026-03-17",
	"gpt-5.4-nano",
	"gpt-5.4-nano-2026-03-17",
	"gpt-5.4-pro",
	"gpt-5.4-pro-2026-03-05",
	"gpt-5.5",
	"gpt-5.5-2026-04-23",
	"gpt-5.6",
	"gpt-5.6-luna",
	"gpt-5.6-sol",
	"gpt-5.6-terra",
	"gpt-6-astra",
	"gpt-6-luna",
	"gpt-6-sol",
	"gpt-6.1-sol",
	"gpt-6.1-terra",
	"gpt-6.2-astra",
	"gpt-6.2-sol",
	"o1",
	"o1-2024-12-17",
	"o3",
	"o3-2025-04-16",
	"o3-mini",
	"o3-mini-2025-01-31",
	"o4-mini",
	"o4-mini-2025-04-16",
}

// ModelIDs returns a sorted copy of the advisory known model id list.
func ModelIDs() []string {
	out := make([]string, len(knownResponsesModelIDs))
	copy(out, knownResponsesModelIDs)
	sort.Strings(out)
	return out
}
