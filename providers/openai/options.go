package openai

import (
	"encoding/json"
	"strings"

	"github.com/openai/openai-go/v3/option"
)

// Option configures an OpenAI Responses model instance at construction time.
type Option func(*model)

// WithDefaultReasoningSummary overrides the summary requested when reasoning
// effort is enabled and the call leaves ReasoningSummary unset. An empty value
// omits the summary. Explicit per-call values, including null, take precedence.
func WithDefaultReasoningSummary(summary string) Option {
	return func(m *model) { m.defaultReasoningSummary = summary }
}

// WithRequestOptions appends raw SDK request options (e.g., custom headers,
// base URL, HTTP client). Per-call CallOptions.Headers override configured
// headers with the same name. Used by tests to point the model at a
// replay server.
func WithRequestOptions(opts ...option.RequestOption) Option {
	return func(m *model) {
		m.requestOpts = append(m.requestOpts, opts...)
	}
}

// WithProviderName overrides the provider identity reported by the model. It
// is intended for provider integrations that reuse the OpenAI Responses
// implementation under another provider namespace. For custom identities, the
// OpenAI-specific options and metadata namespace is resolved once ("azure"
// when the name contains "azure", otherwise "openai") and remains stable
// across calls so multi-step Responses metadata round-trips correctly. Empty
// names and the default "openai" identity preserve the existing per-call
// OpenAI-first, Azure-fallback option resolution.
func WithProviderName(name string) Option {
	return func(m *model) {
		if name == "" {
			return
		}
		m.provider = name
		m.providerOptionsName = ""
		if name != providerName {
			m.providerOptionsName = providerName
			if strings.Contains(name, "azure") {
				m.providerOptionsName = "azure"
			}
		}
	}
}

// WithWebSearchSourcesIncludeSupport controls whether the endpoint supports
// automatically requesting web-search sources. It defaults to true. Disabling
// it does not remove sources explicitly requested in Include.
func WithWebSearchSourcesIncludeSupport(supported bool) Option {
	return func(m *model) {
		m.webSearchSourcesIncludeSupported = supported
	}
}

// WithGenerateID overrides the ID generator used for synthesized identifiers
// (e.g., source/citation IDs, MCP approval dummy tool-call IDs). Tests inject a
// deterministic generator so conformance output is byte-stable.
func WithGenerateID(fn func() string) Option {
	return func(m *model) {
		if fn != nil {
			m.generateID = fn
		}
	}
}

// OpenAIResponsesOptions carries OpenAI Responses-specific configuration from
// CallOptions.ProviderOptions["openai"]. Field names and semantics mirror
// upstream Vercel AI SDK's openaiLanguageModelResponsesOptionsSchema.
type OpenAIResponsesOptions struct {
	// Conversation is an OpenAI Conversation id. Mutually exclusive with
	// PreviousResponseID.
	Conversation string `json:"conversation,omitempty"`
	// Include lists additional output data to request (e.g.
	// "reasoning.encrypted_content", "file_search_call.results",
	// "message.output_text.logprobs").
	Include []string `json:"include,omitempty"`
	// IncludeWebSearchSources controls automatic inclusion of web-search sources.
	// When nil, the model's endpoint capability determines the default.
	IncludeWebSearchSources *bool `json:"includeWebSearchSources,omitempty"`
	// Instructions overrides the system/developer instructions, separate from
	// message history. Used when continuing via PreviousResponseID.
	Instructions string `json:"instructions,omitempty"`
	// Logprobs requests log probabilities. A bool true maps to the maximum top
	// logprobs; a number sets the count (1..20).
	Logprobs *LogprobsOption `json:"logprobs,omitempty"`
	// MaxToolCalls limits the total number of built-in tool invocations.
	MaxToolCalls *int64 `json:"maxToolCalls,omitempty"`
	// Metadata is a key-value map persisted with stored responses.
	Metadata map[string]string `json:"metadata,omitempty"`
	// ParallelToolCalls controls whether tools may run in parallel.
	ParallelToolCalls *bool `json:"parallelToolCalls,omitempty"`
	// PreviousResponseID continues a previous response without resending history.
	PreviousResponseID string `json:"previousResponseId,omitempty"`
	// PromptCacheKey buckets similar requests for prompt caching.
	PromptCacheKey string `json:"promptCacheKey,omitempty"`
	// PromptCacheRetention is "in_memory" (default) or "24h".
	PromptCacheRetention string `json:"promptCacheRetention,omitempty"`
	// PromptCacheOptions configures GPT-5.6+ prompt cache behavior.
	PromptCacheOptions *PromptCacheOptions `json:"promptCacheOptions,omitempty"`
	// ReasoningEffort controls reasoning effort ("none","minimal","low",
	// "medium","high","xhigh","max"). Validated server-side.
	ReasoningEffort string `json:"reasoningEffort,omitempty"`
	// ReasoningEffortUpdate changes the reasoning effort for this response without changing the request-level effort.
	ReasoningEffortUpdate OpenAIReasoningEffortUpdate `json:"reasoningEffortUpdate,omitempty"`
	// CompactionTrigger requests explicit server-side compaction of the current input.
	CompactionTrigger *bool `json:"compactionTrigger,omitempty"`
	// ReasoningMode controls GPT-5.6 reasoning work mode ("standard","pro").
	ReasoningMode string `json:"reasoningMode,omitempty"`
	// ReasoningContext controls GPT-5.6 access to prior reasoning items.
	ReasoningContext string `json:"reasoningContext,omitempty"`
	// ReasoningSummary controls reasoning summary output ("auto","concise",
	// "detailed"). Nil uses the endpoint default; JSON null omits the summary
	// without disabling reasoning effort.
	ReasoningSummary json.RawMessage `json:"reasoningSummary,omitempty"`
	// SafetyIdentifier is a stable identifier for end users.
	SafetyIdentifier string `json:"safetyIdentifier,omitempty"`
	// ServiceTier is "auto","flex","priority","fast","default".
	ServiceTier string `json:"serviceTier,omitempty"`
	// Store controls whether the response is persisted. Defaults to true.
	Store *bool `json:"store,omitempty"`
	// PassThroughUnsupportedFiles passes unsupported file parts through rather
	// than erroring.
	PassThroughUnsupportedFiles *bool `json:"passThroughUnsupportedFiles,omitempty"`
	// StrictJSONSchema controls strict JSON schema validation. Defaults to true.
	StrictJSONSchema *bool `json:"strictJsonSchema,omitempty"`
	// TextFormat fixes the initial wire format independently of the current output schema.
	TextFormat *OpenAIResponsesTextFormat `json:"textFormat,omitempty"`
	// TextVerbosity is "low","medium","high".
	TextVerbosity string `json:"textVerbosity,omitempty"`
	// Truncation is "auto" or "disabled".
	Truncation string `json:"truncation,omitempty"`
	// User is a stable end-user identifier (deprecated upstream in favor of
	// SafetyIdentifier/PromptCacheKey).
	User string `json:"user,omitempty"`
	// SystemMessageMode overrides system message handling ("system",
	// "developer","remove"). Auto-detected when unset.
	SystemMessageMode string `json:"systemMessageMode,omitempty"`
	// ForceReasoning forces reasoning-model handling regardless of model id.
	ForceReasoning *bool `json:"forceReasoning,omitempty"`
	// AllowedTools restricts and optionally requires a subset of tools.
	AllowedTools *AllowedToolsOption `json:"allowedTools,omitempty"`
	// ContextManagement configures server-side compaction.
	ContextManagement []ContextManagementEntry `json:"contextManagement,omitempty"`
}

// ProviderKey returns the provider namespace key.
func (OpenAIResponsesOptions) ProviderKey() string { return "openai" }

// OpenAIReasoningEffortUpdate is a capability-gated reasoning configuration update.
type OpenAIReasoningEffortUpdate string

const (
	// OpenAIReasoningEffortUpdateNone disables reasoning on models that support it, such as GPT-6 Sol and Luna.
	OpenAIReasoningEffortUpdateNone OpenAIReasoningEffortUpdate = "none"
	// OpenAIReasoningEffortUpdateLow selects low reasoning effort.
	OpenAIReasoningEffortUpdateLow OpenAIReasoningEffortUpdate = "low"
	// OpenAIReasoningEffortUpdateMedium selects medium reasoning effort.
	OpenAIReasoningEffortUpdateMedium OpenAIReasoningEffortUpdate = "medium"
	// OpenAIReasoningEffortUpdateHigh selects high reasoning effort.
	OpenAIReasoningEffortUpdateHigh OpenAIReasoningEffortUpdate = "high"
	// OpenAIReasoningEffortUpdateXHigh selects xhigh reasoning effort.
	OpenAIReasoningEffortUpdateXHigh OpenAIReasoningEffortUpdate = "xhigh"
	// OpenAIReasoningEffortUpdateMax selects maximum reasoning effort.
	OpenAIReasoningEffortUpdateMax OpenAIReasoningEffortUpdate = "max"
)

// LogprobsOption accepts either a boolean or an integer count. A bare boolean
// true requests the maximum number of top logprobs; an integer sets the count.
type LogprobsOption struct {
	Bool *bool
	Int  *int64
}

// UnmarshalJSON decodes a bool or number into LogprobsOption.
func (l *LogprobsOption) UnmarshalJSON(data []byte) error {
	if len(data) > 0 && (data[0] == 't' || data[0] == 'f') {
		var b bool
		if err := json.Unmarshal(data, &b); err != nil {
			return err
		}
		l.Bool = &b
		return nil
	}
	var n int64
	if err := json.Unmarshal(data, &n); err != nil {
		return err
	}
	l.Int = &n
	return nil
}

// MarshalJSON encodes a LogprobsOption back to a bool or number.
func (l LogprobsOption) MarshalJSON() ([]byte, error) {
	if l.Bool != nil {
		return json.Marshal(*l.Bool)
	}
	if l.Int != nil {
		return json.Marshal(*l.Int)
	}
	return []byte("null"), nil
}

// AllowedToolsOption restricts the model to a named subset of tools and
// optionally requires one of them. Overrides the request tool choice.
type AllowedToolsOption struct {
	ToolNames []string `json:"toolNames"`
	Mode      string   `json:"mode,omitempty"` // "auto" or "required"
}

// ContextManagementEntry configures a single server-side compaction policy.
type ContextManagementEntry struct {
	Type             string `json:"type"`
	CompactThreshold *int64 `json:"compactThreshold,omitempty"`
}

// PromptCacheOptions controls GPT-5.6+ prompt cache behavior.
type PromptCacheOptions struct {
	// ComparisonResponseID selects a previous response for cache diagnostics.
	ComparisonResponseID string `json:"comparisonResponseId,omitempty"`
	Mode                 string `json:"mode,omitempty"`
	TTL                  string `json:"ttl,omitempty"`
}

// OpenAIAllowedCaller identifies a function-tool invocation context.
type OpenAIAllowedCaller string

const (
	// OpenAIAllowedCallerDirect permits direct model calls.
	OpenAIAllowedCallerDirect OpenAIAllowedCaller = "direct"
	// OpenAIAllowedCallerProgrammatic permits calls from a hosted program.
	OpenAIAllowedCallerProgrammatic OpenAIAllowedCaller = "programmatic"
)

// OpenAIToolOptions carries per-tool OpenAI options attached to a
// provider.Tool via ProviderOptions["openai"].
type OpenAIToolOptions struct {
	// Async controls whether the tool may run asynchronously; nil leaves it unspecified.
	Async *bool `json:"async,omitempty"`
	// DeferLoading defers function tool loading.
	DeferLoading *bool `json:"deferLoading,omitempty"`
	// AllowedCallers controls direct and programmatic invocation contexts.
	AllowedCallers []OpenAIAllowedCaller `json:"allowedCallers,omitempty"`
	// OutputSchema describes the JSON value encoded in string outputs.
	OutputSchema json.RawMessage `json:"outputSchema,omitempty"`
	// Namespace groups function tools under a shared namespace.
	Namespace *OpenAIToolNamespaceOptions `json:"namespace,omitempty"`
}

// ProviderKey returns the provider namespace key.
func (OpenAIToolOptions) ProviderKey() string { return "openai" }

// OpenAIToolNamespaceOptions groups function tools under an OpenAI namespace.
type OpenAIToolNamespaceOptions struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

// OpenAIToolCallerType identifies the context that produced a tool call.
type OpenAIToolCallerType string

const (
	// OpenAIToolCallerDirect identifies a direct model invocation.
	OpenAIToolCallerDirect OpenAIToolCallerType = "direct"
	// OpenAIToolCallerProgram identifies a hosted-program invocation.
	OpenAIToolCallerProgram OpenAIToolCallerType = "program"
)

// OpenAIToolCaller carries programmatic tool-call correlation metadata.
type OpenAIToolCaller struct {
	Type     OpenAIToolCallerType `json:"type"`
	CallerID string               `json:"callerId,omitempty"`
}

// OpenAIPartOptions carries per-content-part and system-message OpenAI options
// used for round-tripping item references, reasoning, approvals, image detail,
// prompt cache breakpoints, replaying additional tool definitions, and positioned reasoning effort updates.
type OpenAIPartOptions struct {
	// TextFormatUpdate changes the output format at an empty system message.
	TextFormatUpdate *OpenAIResponsesTextFormat `json:"textFormatUpdate,omitempty"`
	// ItemID is the OpenAI output item id used to emit item references.
	ItemID string `json:"itemId,omitempty"`
	// ReasoningEncryptedContent is the encrypted reasoning blob for stateless continuation.
	ReasoningEncryptedContent *string `json:"reasoningEncryptedContent,omitempty"`
	// EncryptedContent is the encrypted compaction blob for stateless continuation.
	EncryptedContent *string `json:"encryptedContent,omitempty"`
	// ApprovalRequestID maps an MCP approval request to a tool call.
	ApprovalRequestID string `json:"approvalRequestId,omitempty"`
	// ApprovalID identifies an approval response.
	ApprovalID string `json:"approvalId,omitempty"`
	// ImageDetail is the detail level for input images ("low","high","auto").
	ImageDetail string `json:"imageDetail,omitempty"`
	// PromptCacheBreakpoint marks this input part as an explicit cache breakpoint.
	PromptCacheBreakpoint *PromptCacheBreakpoint `json:"promptCacheBreakpoint,omitempty"`
	// Namespace is the function-call namespace.
	Namespace string `json:"namespace,omitempty"`
	// Async preserves the explicitly present async setting of a returned tool call.
	Async *bool `json:"async,omitempty"`
	// Caller identifies the direct or hosted-program invocation context.
	Caller *OpenAIToolCaller `json:"caller,omitempty"`
	// Phase is the message phase ("commentary","final_answer").
	Phase string `json:"phase,omitempty"`
	// AdditionalTools selects registered definitions to load immediately after an
	// ordinary function result. Definitions in history are validated but not sent.
	// A nil slice is absent; an empty slice suppresses fallback to openai.
	AdditionalTools []OpenAIAdditionalTool `json:"additionalTools,omitzero"`
	// ReasoningEffortUpdate, on a system message with empty content, emits a
	// configuration update at that position in the Responses input. Unsupported
	// updates fail the request instead of being omitted.
	ReasoningEffortUpdate OpenAIReasoningEffortUpdate `json:"reasoningEffortUpdate,omitempty"`
}

// ProviderKey returns the provider namespace key.
func (OpenAIPartOptions) ProviderKey() string { return "openai" }

// PromptCacheBreakpoint marks a message/content part as an explicit cache breakpoint.
type PromptCacheBreakpoint struct {
	Mode string `json:"mode"`
}
