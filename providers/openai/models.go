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
	supportedReasoningEfforts      []string
}

const (
	gpt6SolModelID    = "gpt-6-sol"
	gpt6LunaModelID   = "gpt-6-luna"
	gpt61TerraModelID = "gpt-6.1-terra"
)

var (
	gpt6ReasoningEfforts  = []string{"low", "medium", "high", "xhigh", "max"}
	noneThroughMaxEfforts = []string{"none", "low", "medium", "high", "xhigh", "max"}
)

var (
	oSeriesModelPattern        = regexp.MustCompile(`^o(\d+)(?:-|$)`)
	gptModelPattern            = regexp.MustCompile(`^gpt-(\d+)(?:\.(\d+))?(?:-(.+))?$`)
	standardGPT5VariantPattern = regexp.MustCompile(`^(?:(?:mini|nano|sol|luna|terra)(?:-\d{4}-\d{2}-\d{2})?|\d{4}-\d{2}-\d{2})$`)
	// bedrockModelPrefixPattern matches the Bedrock namespace, with the optional
	// cross-region inference prefix.
	bedrockModelPrefixPattern = regexp.MustCompile(`^(?:(?:global|us|eu|apac|us-gov|jp|au|ca)\.)?openai\.`)
)

type gptVersion struct {
	major   int
	minor   *int
	variant string
}

// getModelCapabilities returns capability flags using anchored OpenAI model
// family parsing and endpoint-specific overrides.
func getModelCapabilities(modelID string) modelCapabilities {
	if prefix := bedrockModelPrefixPattern.FindString(modelID); prefix != "" {
		return getBedrockMantleModelCapabilities(modelID[len(prefix):])
	}
	return getOpenAIModelCapabilities(modelID)
}

func getBedrockMantleModelCapabilities(modelID string) modelCapabilities {
	caps := getOpenAIModelCapabilities(modelID)
	caps.supportsFlexProcessing = false
	caps.supportsPriorityProcessing = false
	caps.supportsNonReasoningParameters = false
	caps.logprobsRequireNonReasoning = false
	caps.supportsConfigurationUpdate = false
	caps.supportsAsyncToolCalling = false
	caps.supportedReasoningEfforts = nil
	return caps
}

func getOpenAIModelCapabilities(modelID string) modelCapabilities {
	oVersion, hasOSeriesVersion := parseOSeriesVersion(modelID)
	gpt, hasGPTVersion := parseGPTVersion(modelID)
	isGPTChat := hasGPTVersion && gpt.minor == nil && strings.HasPrefix(gpt.variant, "chat")
	isGPTNano := hasGPTVersion && strings.HasPrefix(gpt.variant, "nano")

	isReasoning := hasOSeriesVersion || (hasGPTVersion && gpt.major >= 5 && !isGPTChat)
	supportsFlex := (hasOSeriesVersion && oVersion >= 3) || (hasGPTVersion && gpt.major >= 5 && !isGPTChat)
	if modelID == "gpt-6.2-astra" || modelID == "gpt-6.2-sol" {
		supportsFlex = false
	}
	supportsPriority := strings.HasPrefix(modelID, "gpt-4") ||
		(hasGPTVersion && gpt.major >= 5 && !isGPTNano && !isGPTChat) ||
		(hasOSeriesVersion && oVersion >= 3)
	isGPT6OrLater := hasGPTVersion && gpt.major >= 6
	isGPT6WithNone := modelID == gpt6SolModelID || modelID == gpt6LunaModelID || modelID == gpt61TerraModelID
	supportsNonReasoningParams := isGPT6WithNone ||
		(hasGPTVersion && gpt.major == 5 && gpt.minor != nil && *gpt.minor >= 1)
	isStandardGPT5 := hasGPTVersion && gpt.major == 5 &&
		(gpt.variant == "" || standardGPT5VariantPattern.MatchString(gpt.variant))
	var supportedReasoningEfforts []string
	switch {
	case isGPT6WithNone:
		supportedReasoningEfforts = noneThroughMaxEfforts
	case isGPT6OrLater:
		supportedReasoningEfforts = gpt6ReasoningEfforts
	case isStandardGPT5:
		supportedReasoningEfforts = getGPT5ReasoningEfforts(gpt.minor)
	}

	mode := "system"
	if isReasoning {
		mode = "developer"
	}
	return modelCapabilities{
		isReasoningModel:               isReasoning,
		systemMessageMode:              mode,
		supportsFlexProcessing:         supportsFlex,
		supportsPriorityProcessing:     supportsPriority,
		supportsNonReasoningParameters: supportsNonReasoningParams,
		logprobsRequireNonReasoning:    isGPT6OrLater,
		supportsConfigurationUpdate:    isGPT6OrLater,
		supportsAsyncToolCalling:       isGPT6OrLater,
		supportedReasoningEfforts:      supportedReasoningEfforts,
	}
}

func getGPT5ReasoningEfforts(minor *int) []string {
	switch {
	case minor == nil || *minor == 0:
		return []string{"minimal", "low", "medium", "high"}
	case *minor == 1:
		return []string{"none", "low", "medium", "high"}
	case *minor < 6:
		return []string{"none", "low", "medium", "high", "xhigh"}
	default:
		return noneThroughMaxEfforts
	}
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
	"gpt-4o-audio-preview",
	"gpt-4o-audio-preview-2024-12-17",
	"gpt-4o-mini",
	"gpt-4o-mini-2024-07-18",
	"gpt-4o-mini-search-preview",
	"gpt-4o-mini-search-preview-2025-03-11",
	"gpt-4o-search-preview",
	"gpt-4o-search-preview-2025-03-11",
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
	gpt61TerraModelID,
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
