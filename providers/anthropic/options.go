package anthropic

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"

	"github.com/anthropics/anthropic-sdk-go/v2/option"
	"github.com/grafana/ai-sdk/provider"
)

// Option configures an Anthropic model instance.
type Option func(*model)

// WithRequestOptions appends raw SDK request options (e.g., custom headers, base URL).
func WithRequestOptions(opts ...option.RequestOption) Option {
	return func(m *model) {
		m.requestOpts = append(m.requestOpts, opts...)
	}
}

// WithHTTPClient sets the HTTP client for model requests and, on Vertex, for
// the OAuth token requests of key-based credentials. Metadata-server
// credentials use their own client. On Vertex, authorization is layered onto
// the client; passing a raw SDK client option through [WithRequestOptions]
// instead can replace the authorized client.
func WithHTTPClient(client *http.Client) Option {
	return func(m *model) { m.httpClient = client }
}

// StructuredOutputMode controls how Anthropic JSON response formats are requested.
type StructuredOutputMode string

const (
	StructuredOutputAuto     StructuredOutputMode = "auto"
	StructuredOutputFormat   StructuredOutputMode = "outputFormat"
	StructuredOutputJSONTool StructuredOutputMode = "jsonTool"
)

// AnthropicOptions carries Anthropic-specific configuration from
// CallOptions.ProviderOptions["anthropic"].
type AnthropicOptions struct {
	Thinking               *ThinkingConfig      `json:"thinking,omitempty"`
	StructuredOutputMode   StructuredOutputMode `json:"structuredOutputMode,omitempty"`
	DisableParallelToolUse *bool                `json:"disableParallelToolUse,omitempty"`
	Effort                 string               `json:"effort,omitempty"` // "low", "medium", "high", "xhigh", "max"
	// SendReasoning controls replay of assistant reasoning. Nil defaults to true.
	SendReasoning *bool             `json:"sendReasoning,omitempty"`
	CacheControl  *CacheControlType `json:"cacheControl,omitempty"`
	Metadata      *RequestMetadata  `json:"metadata,omitempty"`
	Speed         *InferenceSpeed   `json:"speed,omitempty"`
	ServiceTier   *ServiceTier      `json:"serviceTier,omitempty"`
	InferenceGeo  *InferenceGeo     `json:"inferenceGeo,omitempty"`
	Betas         []string          `json:"betas,omitempty"`
	// Safeguards requests opt-in dangerous-tool-use classification. A nonempty
	// list sends the dangerous-tool-use-2026-09-03 beta. Confirm Anthropic has
	// authorized it for the credential, model, and endpoint before enabling it.
	Safeguards []AnthropicSafeguard `json:"safeguards,omitempty"`
	MCPServers []MCPServer          `json:"mcpServers,omitempty"`
	TaskBudget *TaskBudgetConfig    `json:"taskBudget,omitempty"`
	Container  *Container           `json:"container,omitempty"`
	// ToolStreaming controls whether function tools receive a default
	// `eager_input_streaming: true` on streaming requests. A nil value
	// is treated as true, matching upstream's `?? true` semantics.
	// Per-tool AnthropicToolOptions.EagerInputStreaming always wins over
	// this model-level default.
	ToolStreaming *bool             `json:"toolStreaming,omitempty"`
	Fallbacks     *FallbackConfig   `json:"fallbacks,omitempty"`
	Compaction    *CompactionConfig `json:"compaction,omitempty"`
}

func (AnthropicOptions) ProviderKey() string { return "anthropic" }

// RequestMetadata identifies an opaque caller to the Anthropic API.
type RequestMetadata struct {
	// UserID must not contain personal information. Nil omits metadata.
	UserID *string `json:"userId,omitempty"`
}

// InferenceSpeed sets the inference speed of the primary attempt.
type InferenceSpeed string

const (
	// InferenceSpeedStandard requests standard inference.
	InferenceSpeedStandard InferenceSpeed = "standard"
	// InferenceSpeedFast requests fast-mode inference and its beta.
	InferenceSpeedFast InferenceSpeed = "fast"
)

// ServiceTier controls admission to a provider's inference service.
type ServiceTier string

const (
	// ServiceTierAuto uses Anthropic's default admission policy.
	ServiceTierAuto ServiceTier = "auto"
	// ServiceTierStandardOnly limits Anthropic admission to standard capacity.
	ServiceTierStandardOnly ServiceTier = "standard_only"
	// ServiceTierStandard is the standard tier for compatible endpoints.
	ServiceTierStandard ServiceTier = "standard"
	// ServiceTierPriority is the priority tier for compatible endpoints.
	ServiceTierPriority ServiceTier = "priority"
)

// InferenceGeo limits where inference can run.
type InferenceGeo string

const (
	// InferenceGeoGlobal allows inference in any available geography.
	InferenceGeoGlobal InferenceGeo = "global"
	// InferenceGeoUS limits inference to US infrastructure.
	InferenceGeoUS InferenceGeo = "us"
)

// CompactionType identifies an on-demand compaction operation.
type CompactionType string

// CompactionSummarize requests an authenticated conversation summary.
const CompactionSummarize CompactionType = "summarize"

// CompactionConfig requests on-demand compaction and adds the compact-2026-09-04
// beta. It cannot be combined with the raw contextManagement call option.
type CompactionConfig struct {
	Type         CompactionType `json:"type"`
	Instructions *string        `json:"instructions,omitempty"`
}

// AnthropicSafeguardType identifies an Anthropic safeguard classifier.
type AnthropicSafeguardType string

const (
	// AnthropicSafeguardDangerousToolUse requests dangerous-tool-use classification.
	AnthropicSafeguardDangerousToolUse AnthropicSafeguardType = "dangerous_tool_use"
)

// AnthropicSafeguard configures an opt-in classifier. A non-nil
// ClassifierContext pointer preserves even an empty JSON object on the wire.
// Returned verdicts are exposed as anthropic.safeguardResults in provider
// metadata; streams retain the last non-null verdict. Verdicts do not enforce
// a tool-execution policy.
type AnthropicSafeguard struct {
	Type              AnthropicSafeguardType      `json:"type"`
	ClassifierContext *map[string]json.RawMessage `json:"classifierContext,omitempty"`
}

// FallbackConfig configures Anthropic server-side refusal fallbacks.
// Use [DefaultFallbacks] for Anthropic's recommended model or
// [FallbackChain] for an explicit ordered chain.
type FallbackConfig struct {
	Default bool
	Chain   []Fallback
}

// DefaultFallbacks selects Anthropic's recommended fallback model.
func DefaultFallbacks() *FallbackConfig { return &FallbackConfig{Default: true} }

// FallbackChain configures an explicit ordered server-side fallback chain.
func FallbackChain(entries ...Fallback) *FallbackConfig {
	chain := make([]Fallback, len(entries))
	copy(chain, entries)
	return &FallbackConfig{Chain: chain}
}

// MarshalJSON emits the upstream `"default" | Fallback[]` provider-option shape.
func (f FallbackConfig) MarshalJSON() ([]byte, error) {
	if err := validateFallbackConfig(&f); err != nil {
		return nil, err
	}
	if f.Default {
		return json.Marshal("default")
	}
	if f.Chain == nil {
		return []byte("[]"), nil
	}
	return json.Marshal(f.Chain)
}

// UnmarshalJSON decodes the upstream `"default" | Fallback[]` provider-option shape.
func (f *FallbackConfig) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if bytes.Equal(trimmed, []byte("null")) {
		return fmt.Errorf("anthropic: fallbacks must be \"default\" or an array")
	}
	if bytes.Equal(trimmed, []byte(`"default"`)) {
		f.Default = true
		f.Chain = nil
		return nil
	}
	var chain []Fallback
	if err := json.Unmarshal(data, &chain); err != nil {
		return fmt.Errorf("anthropic: decoding fallbacks: %w", err)
	}
	f.Default = false
	f.Chain = chain
	return validateFallbackConfig(f)
}

func validateFallbackConfig(config *FallbackConfig) error {
	if config == nil {
		return nil
	}
	if config.Default {
		if len(config.Chain) > 0 {
			return fmt.Errorf("anthropic: default fallbacks cannot include an explicit chain")
		}
		return nil
	}
	for i, fallback := range config.Chain {
		if fallback.Model == "" {
			return fmt.Errorf("anthropic: fallback %d requires a model", i)
		}
		if fallback.Speed != "" && fallback.Speed != FallbackSpeedFast && fallback.Speed != FallbackSpeedStandard {
			return fmt.Errorf("anthropic: fallback %d has invalid speed %q", i, fallback.Speed)
		}
		for _, field := range []struct {
			name  string
			value json.RawMessage
		}{
			{name: "thinking", value: fallback.Thinking},
			{name: "output_config", value: fallback.OutputConfig},
		} {
			name, value := field.name, field.value
			if len(value) == 0 {
				continue
			}
			trimmed := bytes.TrimSpace(value)
			if !json.Valid(trimmed) || len(trimmed) == 0 || trimmed[0] != '{' {
				return fmt.Errorf("anthropic: fallback %d %s must be an object", i, name)
			}
		}
	}
	return nil
}

// Fallback describes one explicit Anthropic server-side fallback attempt.
type Fallback struct {
	Model        string          `json:"model"`
	MaxTokens    *int            `json:"max_tokens,omitempty"`
	Thinking     json.RawMessage `json:"thinking,omitempty"`
	OutputConfig json.RawMessage `json:"output_config,omitempty"`
	Speed        FallbackSpeed   `json:"speed,omitempty"`
}

// FallbackSpeed identifies a fallback inference speed mode.
type FallbackSpeed string

const (
	// FallbackSpeedStandard uses standard Anthropic inference.
	FallbackSpeedStandard FallbackSpeed = "standard"
	// FallbackSpeedFast uses Anthropic fast-mode inference.
	FallbackSpeedFast FallbackSpeed = "fast"
)

// AnthropicSystemMessageOptions carries Anthropic options for a system message.
type AnthropicSystemMessageOptions struct {
	ToolChanges  []ToolChange      `json:"toolChanges,omitempty"`
	CacheControl *CacheControlType `json:"cacheControl,omitempty"`
}

func (AnthropicSystemMessageOptions) ProviderKey() string { return "anthropic" }

// ToolChangeType identifies a mid-conversation tool-set mutation.
type ToolChangeType string

const (
	// ToolAddition adds a declared tool to the active conversation tool set.
	ToolAddition ToolChangeType = "tool_addition"
	// ToolRemoval removes a declared tool from the active conversation tool set.
	ToolRemoval ToolChangeType = "tool_removal"
)

// ToolChange adds or removes a declared tool from a conversation.
type ToolChange struct {
	Type     ToolChangeType `json:"type"`
	ToolName string         `json:"toolName"`
}

// MCPServer configures a remote MCP server for tool execution.
type MCPServer struct {
	Name               string                `json:"name"`
	URL                string                `json:"url"`
	AuthorizationToken *string               `json:"authorizationToken,omitempty"`
	ToolConfiguration  *MCPToolConfiguration `json:"toolConfiguration,omitempty"`
}

// MCPToolConfiguration controls which tools are available from an MCP server.
type MCPToolConfiguration struct {
	Enabled      *bool    `json:"enabled,omitempty"`
	AllowedTools []string `json:"allowedTools,omitempty"`
}

// Container configures Anthropic's code-execution container.
type Container struct {
	ID     string           `json:"id,omitempty"`
	Skills []ContainerSkill `json:"skills,omitempty"`
}

// ContainerSkillType identifies who owns a container skill.
type ContainerSkillType string

const (
	// ContainerSkillAnthropic is an Anthropic-provided skill, such as pptx.
	ContainerSkillAnthropic ContainerSkillType = "anthropic"
	// ContainerSkillCustom is a skill uploaded to the caller's Anthropic
	// workspace, identified by a provider reference.
	ContainerSkillCustom ContainerSkillType = "custom"
)

// ContainerSkill configures a skill loaded into an Anthropic container.
// Skills require the code-execution tool; the request carries a warning when
// no code_execution_20250825 or code_execution_20260120 tool is present.
//
// An [ContainerSkillAnthropic] skill sets SkillID. A [ContainerSkillCustom]
// skill sets ProviderReference, whose "anthropic" entry is the skill ID.
// An empty Version is omitted, which selects the latest version.
type ContainerSkill struct {
	Type              ContainerSkillType `json:"type"`
	SkillID           string             `json:"skillId,omitempty"`
	ProviderReference map[string]string  `json:"providerReference,omitempty"`
	Version           string             `json:"version,omitempty"`
}

// ResolveSkillID returns the Anthropic skill ID the request sends: SkillID for
// an Anthropic skill, and the "anthropic" provider-reference entry for a
// custom skill. It fails for a custom skill without a non-empty "anthropic"
// entry and for an unknown type.
func (s ContainerSkill) ResolveSkillID() (string, error) {
	switch s.Type {
	case ContainerSkillAnthropic:
		return s.SkillID, nil
	case ContainerSkillCustom:
		id, ok := s.ProviderReference["anthropic"]
		if !ok {
			providers := make([]string, 0, len(s.ProviderReference))
			for name := range s.ProviderReference {
				providers = append(providers, name)
			}
			sort.Strings(providers)
			return "", fmt.Errorf("no provider reference found for provider anthropic; available providers: %s", strings.Join(providers, ", "))
		}
		if id == "" {
			return "", errors.New("empty provider reference for provider anthropic")
		}
		return id, nil
	default:
		return "", fmt.Errorf("unsupported type %q", s.Type)
	}
}

// ThinkingType identifies the thinking/reasoning mode.
type ThinkingType string

const (
	ThinkingEnabled  ThinkingType = "enabled"
	ThinkingDisabled ThinkingType = "disabled"
	ThinkingAdaptive ThinkingType = "adaptive"
	// ThinkingBetweenTools runs without up-front thinking but returns short
	// progress notes between tool calls as thinking blocks. It is the lowest
	// thinking setting on claude-sonnet-5-5, which rejects ThinkingDisabled,
	// and is accepted only at low, medium, and high effort. Display and
	// BudgetTokens must be unset.
	ThinkingBetweenTools ThinkingType = "between_tools"
)

// ThinkingDisplay controls whether thinking content is included in the
// adaptive-thinking response. Newer models (Opus 4.7+) omit thinking text by
// default; set this to ThinkingDisplaySummarized to receive reasoning output.
type ThinkingDisplay string

const (
	// ThinkingDisplaySummarized returns thinking content normally.
	ThinkingDisplaySummarized ThinkingDisplay = "summarized"
	// ThinkingDisplayOmitted redacts the thinking text but keeps a signature
	// for multi-turn continuity.
	ThinkingDisplayOmitted ThinkingDisplay = "omitted"
	// ThinkingDisplayUpdates returns thinking updates between tool calls.
	ThinkingDisplayUpdates ThinkingDisplay = "updates"
)

// ThinkingPrefixMismatchBehavior specifies how the server handles a thinking block
// that does not match the replayed conversation prefix.
type ThinkingPrefixMismatchBehavior string

const (
	// ThinkingPrefixMismatchError rejects the request.
	ThinkingPrefixMismatchError ThinkingPrefixMismatchBehavior = "error"
	// ThinkingPrefixMismatchDropBlock drops the mismatched block.
	ThinkingPrefixMismatchDropBlock ThinkingPrefixMismatchBehavior = "drop_block"
)

// ThinkingBlockBinding sets the server policy for replayed thinking blocks.
type ThinkingBlockBinding struct {
	PrefixMismatchBehavior ThinkingPrefixMismatchBehavior `json:"prefixMismatchBehavior"`
}

// ThinkingConfig controls the thinking/reasoning mode.
type ThinkingConfig struct {
	Type         ThinkingType `json:"type,omitempty"`
	BudgetTokens int          `json:"budgetTokens,omitempty"` // required when Type == ThinkingEnabled
	// Display controls visibility of thinking content. Only honored when
	// Type == ThinkingAdaptive (mirrors upstream anthropic-language-model.ts).
	Display ThinkingDisplay `json:"display,omitempty"`
	// BlockBinding applies with adaptive thinking or when Type is unset.
	BlockBinding *ThinkingBlockBinding `json:"blockBinding,omitempty"`
}

// UnmarshalJSON decodes fields according to the thinking mode.
func (t *ThinkingConfig) UnmarshalJSON(data []byte) error {
	type fields ThinkingConfig
	result := fields(*t)
	wire := struct {
		*fields
		BudgetTokens json.RawMessage `json:"budgetTokens"`
		Display      json.RawMessage `json:"display"`
		BlockBinding json.RawMessage `json:"blockBinding"`
	}{fields: &result}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	if result.Type != "" {
		if len(wire.BudgetTokens) > 0 {
			if err := json.Unmarshal(wire.BudgetTokens, &result.BudgetTokens); err != nil {
				return fmt.Errorf("decoding thinking.budgetTokens: %w", err)
			}
		}
		if len(wire.Display) > 0 {
			if err := json.Unmarshal(wire.Display, &result.Display); err != nil {
				return fmt.Errorf("decoding thinking.display: %w", err)
			}
		}
	}
	if len(wire.BlockBinding) > 0 && (result.Type == "" || result.Type == ThinkingAdaptive) {
		if err := json.Unmarshal(wire.BlockBinding, &result.BlockBinding); err != nil {
			return fmt.Errorf("decoding thinking.blockBinding: %w", err)
		}
	}
	*t = ThinkingConfig(result)
	return nil
}

// TaskBudgetType identifies the task-budget unit.
type TaskBudgetType string

const (
	// TaskBudgetTokens scopes the budget to model tokens.
	TaskBudgetTokens TaskBudgetType = "tokens"
)

// TaskBudgetConfig describes an advisory token budget for agentic workflows.
// The budget informs the model of the total token budget for the current task
// so it can prioritize work and wind down gracefully. It does not enforce a
// hard limit.
type TaskBudgetConfig struct {
	Type TaskBudgetType `json:"type"`
	// Total is the total token budget for the session. Anthropic's API
	// requires this to be at least 20000 (validated server-side).
	Total int64 `json:"total"`
	// Remaining is the tokens left in the budget. When nil, the API defaults
	// it to Total.
	Remaining *int64 `json:"remaining,omitempty"`
}

// AnthropicToolOptions carries Anthropic-specific configuration from
// tool.ProviderOptions["anthropic"] on individual function tool definitions.
type AnthropicToolOptions struct {
	DeferLoading        *bool             `json:"deferLoading,omitempty"`
	AllowedCallers      []string          `json:"allowedCallers,omitzero"`
	EagerInputStreaming *bool             `json:"eagerInputStreaming,omitempty"`
	CacheControl        *CacheControlType `json:"cacheControl,omitempty"`
}

func (AnthropicToolOptions) ProviderKey() string { return "anthropic" }

// CacheControlType carries the cache control type and optional TTL.
type CacheControlType struct {
	Type string `json:"type"`
	TTL  string `json:"ttl,omitempty"`
}

// AnthropicCacheControl carries per-part cache control configuration.
// Used on message and content part ProviderOptions for cache control only.
type AnthropicCacheControl struct {
	CacheType string
	TTL       string
}

func (AnthropicCacheControl) ProviderKey() string { return "anthropic" }

// CacheControl returns a ProviderOption that configures cache control on a
// content part, message, or tool definition. Common usage:
//
//	provider.ContentPart{Type: provider.ContentPartTypeText,
//	    Text:            "cached context",
//	    ProviderOptions: provider.BuildProviderOptions(anthropic.CacheControl("ephemeral")),
//	}
func CacheControl(cacheType string) provider.ProviderOption {
	return AnthropicCacheControl{CacheType: cacheType}
}

// CacheControlWithTTL returns a ProviderOption with cache control type and TTL.
func CacheControlWithTTL(cacheType, ttl string) provider.ProviderOption {
	return AnthropicCacheControl{CacheType: cacheType, TTL: ttl}
}
