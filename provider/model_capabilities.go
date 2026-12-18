package provider

// ModelEndpoint names an endpoint in a provider's public model catalog.
type ModelEndpoint string

const (
	EndpointMessages          ModelEndpoint = "messages"
	EndpointResponses         ModelEndpoint = "responses"
	EndpointChat              ModelEndpoint = "chat"
	EndpointEmbedding         ModelEndpoint = "embedding"
	EndpointImage             ModelEndpoint = "image"
	EndpointTranscription     ModelEndpoint = "transcription"
	EndpointSpeechTranslation ModelEndpoint = "speechTranslation"
	EndpointSpeech            ModelEndpoint = "speech"
	EndpointDecision          ModelEndpoint = "decision"
	EndpointRealtime          ModelEndpoint = "realtime"
	EndpointLive              ModelEndpoint = "live"
)

// ModelOperation identifies the operation an endpoint exposes.
type ModelOperation string

const (
	OperationLanguage          ModelOperation = "language"
	OperationEmbedding         ModelOperation = "embedding"
	OperationImage             ModelOperation = "image"
	OperationTranscription     ModelOperation = "transcription"
	OperationSpeechTranslation ModelOperation = "speechTranslation"
	OperationSpeech            ModelOperation = "speech"
	OperationDecision          ModelOperation = "decision"
	OperationRealtime          ModelOperation = "realtime"
)

// ModelCapabilitiesResult is a snapshot of a provider's public catalog for one
// exact model ID, including aliases published by the provider. It describes
// the registered upstream catalog, not live availability, request validation,
// or operations and options implemented by the Go adapter.
type ModelCapabilitiesResult struct {
	Provider  string
	ModelID   string
	Endpoints map[ModelEndpoint]EndpointCapabilities
}

// EndpointCapabilities describes an endpoint's operation and published metadata.
// ProviderOptions is nil for endpoints that don't declare option metadata.
type EndpointCapabilities struct {
	Operation       ModelOperation
	Capabilities    OperationCapabilities
	ProviderOptions map[string]ModelProviderOption
}

// ModelProviderOption is a published provider option's description and support.
type ModelProviderOption struct {
	Description string
	Support     ModelCapability
}

// CapabilityState distinguishes unknown, unsupported, supported, and conditional support.
type CapabilityState uint8

const (
	CapabilityUnknown CapabilityState = iota
	CapabilityUnsupported
	CapabilitySupported
	CapabilityConditional
)

// ModelCapability is declared support for a catalog feature. Condition is set
// only for conditional support and is descriptive text, not an expression.
// The zero value represents declared unknown support, not an omitted field.
type ModelCapability struct {
	State     CapabilityState
	Condition string
}

// OperationCapabilities holds operation-specific metadata. Use a type switch
// on the concrete capability value to access the fields for an operation.
type OperationCapabilities interface{ operationCapabilities() }

// LanguageCapabilities describes a language endpoint. Nil optional fields and
// nil reasoning effort lists are undeclared, not explicitly unsupported.
type LanguageCapabilities struct {
	Inputs               LanguageInputs
	ObjectGeneration     ModelCapability
	Tools                LanguageTools
	Reasoning            LanguageReasoning
	Sampling             LanguageSampling
	ServiceTiers         *LanguageServiceTiers
	PromptCache          *LanguagePromptCache
	ConfigurationUpdates *bool
	StructuredOutput     *LanguageStructuredOutput
	Compaction           *ModelCapability
}

func (LanguageCapabilities) operationCapabilities() {}

// LanguageInputs describes the media inputs accepted by a language endpoint.
type LanguageInputs struct {
	Image ModelCapability
	Audio ModelCapability
	Video *ModelCapability
}

// LanguageTools describes tool use and streaming, with endpoint-specific fields.
type LanguageTools struct {
	Usage         ModelCapability
	Streaming     ModelCapability
	ForcedChoice  *bool
	ComputerUse   *ModelCapability
	WebSearch     *ModelCapability
	ToolSearch    *ModelCapability
	WithReasoning *bool
	Async         *bool
	VideoRead     *bool
}

// LanguageReasoning describes reasoning support, efforts, and model-specific modes.
type LanguageReasoning struct {
	Support                   ModelCapability
	Efforts                   []string
	Adaptive                  *bool
	Budget                    *bool
	CanDisable                *bool
	CanDisableAboveHighEffort *bool
	BetweenTools              *bool
}

// LanguageSampling describes support for sampling options and log probabilities.
type LanguageSampling struct {
	Temperature ModelCapability
	TopP        ModelCapability
	TopK        *ModelCapability
	Logprobs    ModelCapability
}

// LanguageServiceTiers describes support for the flex and priority tiers.
type LanguageServiceTiers struct {
	Flex     bool
	Priority bool
}

// LanguagePromptCache describes prompt cache retention and options support.
type LanguagePromptCache struct {
	Retention bool
	Options   ModelCapability
}

// LanguageStructuredOutput describes native structured output support.
type LanguageStructuredOutput struct {
	Native bool
}

// EmbeddingCapabilities describes default and custom embedding dimensions.
type EmbeddingCapabilities struct {
	DefaultDimensions int
	CustomDimensions  ModelCapability
}

func (EmbeddingCapabilities) operationCapabilities() {}

// ImageCapabilities describes image generation sizes, input support, and
// limits. A nil MaxImagesPerCall means no fixed limit is declared.
type ImageCapabilities struct {
	Sizes            ImageSizes
	FileInput        ModelCapability
	MaskInput        ModelCapability
	MaxImagesPerCall *int
}

func (ImageCapabilities) operationCapabilities() {}

// ImageSizes is either a list of presets or a description of supported sizes.
// When the catalog supplies a description, Presets is nil.
type ImageSizes struct {
	Presets     []string
	Description string
}

// TranscriptionCapabilities describes transcription and its optional controls.
type TranscriptionCapabilities struct {
	Transcription  ModelCapability
	Streaming      ModelCapability
	Duration       ModelCapability
	Segments       ModelCapability
	Language       ModelCapability
	StreamingDelay *ModelCapability
}

func (TranscriptionCapabilities) operationCapabilities() {}

// SpeechTranslationCapabilities describes which outputs speech translation returns.
type SpeechTranslationCapabilities struct {
	TranslatedAudio  ModelCapability
	TranslatedText   ModelCapability
	SourceTranscript ModelCapability
}

func (SpeechTranslationCapabilities) operationCapabilities() {}

// SpeechCapabilities describes support for speech generation controls.
type SpeechCapabilities struct {
	Instructions ModelCapability
}

func (SpeechCapabilities) operationCapabilities() {}

// DecisionCapabilities describes supported questions, inputs, and controls.
type DecisionCapabilities struct {
	QuestionTypes   DecisionQuestionTypes
	Inputs          DecisionInputs
	Reasoning       ModelCapability
	MaxOutputTokens ModelCapability
}

func (DecisionCapabilities) operationCapabilities() {}

// DecisionQuestionTypes describes the supported decision answer shapes.
type DecisionQuestionTypes struct {
	Boolean ModelCapability
	Choice  ModelCapability
	Score   ModelCapability
	Box     ModelCapability
}

// DecisionInputs describes inputs accepted by a decision endpoint.
type DecisionInputs struct {
	Image ModelCapability
}

// RealtimeCapabilities describes conversation modes and connectivity.
type RealtimeCapabilities struct {
	Conversation RealtimeConversation
	Transports   []RealtimeTransport
	Connections  []RealtimeConnection
}

func (RealtimeCapabilities) operationCapabilities() {}

// RealtimeConversation identifies the conversation mode for an endpoint.
type RealtimeConversation string

const (
	RealtimeConversationContinuous RealtimeConversation = "continuous"
	RealtimeConversationTurnBased  RealtimeConversation = "turn-based"
)

// RealtimeTransport is a protocol used to connect to a realtime endpoint.
type RealtimeTransport string

const (
	RealtimeTransportWebsocket RealtimeTransport = "websocket"
	RealtimeTransportWebRTC    RealtimeTransport = "webrtc"
)

// RealtimeConnection identifies a transport and authentication arrangement.
type RealtimeConnection string

const (
	RealtimeConnectionClientSecretWebsocket RealtimeConnection = "client-secret-websocket"
	RealtimeConnectionServerWebsocket       RealtimeConnection = "server-websocket"
	RealtimeConnectionWebRTC                RealtimeConnection = "webrtc"
)
