## MODIFIED Requirements

### Requirement: Portable reasoning effort mapping

The provider SHALL preserve a supported portable effort. Otherwise it SHALL select the highest supported lower level, or the lowest supported higher level if there is no lower level, ordered from `minimal` through `max`. It SHALL select `none` only when requested and supported; unsupported `none` SHALL map to the lowest positive effort. A changed effort SHALL emit a `compatibility` warning for `reasoning` naming both levels.

#### Scenario: Portable effort rounds to a catalog level
- **WHEN** a `gpt-6-astra` request sets portable reasoning `none` without a provider override
- **THEN** it sends effort `low` and emits a `compatibility` warning for `reasoning` with details `reasoning "none" is not directly supported by this model. mapped to effort "low".`
- **AND** a `gpt-5` request for `xhigh` sends `high` with a corresponding warning

#### Scenario: No declared effort list
- **WHEN** a reasoning model with no declared effort list receives a portable level
- **THEN** the portable level passes without rounding
- **AND** an unlisted non-reasoning ID only emits reasoning settings when reasoning is explicitly forced

### Requirement: Responses catalog effort levels

Native Responses SHALL use the registered upstream per-ID language catalog: exact ID, then the same ID with one trailing YYYY-MM-DD suffix removed, then the generic reasoning or non-reasoning row. Every consumed capability SHALL match that row independently. Mantle SHALL retain its endpoint-specific classification and overrides; forced reasoning alone SHALL NOT enable native catalog capabilities.

#### Scenario: Listed model efforts
- **WHEN** a listed model or its dated snapshot resolves capabilities
- **THEN** it SHALL use that model's declared effort list, including o-series low/medium/high, GPT-5-pro high, GPT-5.2-pro and GPT-5.4-pro medium/high/xhigh, and chat-latest medium where declared

#### Scenario: Unlisted model fallback
- **WHEN** the model is an anchored o-series or GPT-5+ ID other than a major-only GPT chat variant
- **THEN** it SHALL use generic reasoning efforts low/medium/high/xhigh/max, configuration updates, async tools, flex and priority, with no sampling at none or legacy cache retention
- **AND** other unlisted IDs, including fine-tunes and proxy names, SHALL use the generic non-reasoning row

#### Scenario: Portable none maps to a supported effort
- **WHEN** o3-mini or o4-mini receives portable reasoning none
- **THEN** the request SHALL send low with the canonical compatibility warning

#### Scenario: Sol, Luna, and Terra retain non-reasoning controls
- **WHEN** gpt-6-sol, gpt-6-luna, or gpt-6.1-terra, including dated snapshots, receives effective effort none
- **THEN** it SHALL retain temperature, topP and logprobs without warnings
- **AND** at positive effort it SHALL omit those fields with unsupported warnings

#### Scenario: Mantle retains its endpoint behavior
- **WHEN** openai.gpt-6.1-terra receives portable none and sampling settings
- **THEN** it SHALL send none without rounding and omit temperature and topP with unsupported warnings

#### Scenario: Standard GPT-5 models
- **WHEN** a listed standard GPT-5 model or its dated snapshot resolves capabilities
- **THEN** it SHALL declare the row's efforts: GPT-5 minimal/low/medium/high, GPT-5.1 none/low/medium/high, GPT-5.2 through GPT-5.5 additionally xhigh, and GPT-5.6 additionally max
- **AND** unlisted GPT-5 minors SHALL use the generic reasoning row rather than extrapolating these lists

#### Scenario: GPT-6 and later models
- **WHEN** a listed GPT-6 model or an unlisted GPT-6+ reasoning model resolves capabilities
- **THEN** it SHALL support configuration updates and async calling, with the row's declared efforts
- **AND** gpt-6-sol, gpt-6-luna and gpt-6.1-terra and their dated snapshots SHALL additionally support none

#### Scenario: Only exact GPT-6 catalog exceptions support portable none
- **WHEN** a GPT-6+ reasoning model outside the listed none-capable rows and their dated snapshots, such as gpt-6.1-sol or gpt-6-luna-fast, receives portable none
- **THEN** it SHALL send low with the compatibility warning
- **AND** a Mantle-prefixed model SHALL retain its endpoint-specific effort and sampling behavior

### Requirement: OpenAI reasoning configuration update and explicit compaction trigger

The provider SHALL accept reasoningEffortUpdate none/low/medium/high/xhigh/max (others invalid) and optional compactionTrigger. Eligible catalog-supported standard-mode updates without automatic context management/truncation and with a model-supported effort SHALL prepend {"type":"configuration_update","reasoning":{"effort":<update>}} before converted prompt items. Request-level controls SHALL NOT mutate caller messages, change request effort, persist as conversation content or alter defaults.

#### Scenario: Independent update with previous response
- **WHEN** a `gpt-6-astra` request has `reasoningEffort: low`, `reasoningEffortUpdate: high`, `previousResponseId`, and a user prompt
- **THEN** input begins with the configuration update and then the converted user prompt, the top-level reasoning effort remains `low`, and `previous_response_id` is retained without warning

#### Scenario: Unsupported configuration update
- **WHEN** a GPT-5.6 request specifies `reasoningEffortUpdate: high`
- **THEN** no configuration update is sent and an `unsupported` `reasoningEffortUpdate` warning is returned

#### Scenario: Update effort unsupported by the model
- **WHEN** a `gpt-6-astra` request specifies `reasoningEffortUpdate: none`
- **THEN** no request-level configuration update is sent and an `unsupported` `reasoningEffortUpdate` warning lists the model's supported efforts
- **AND** the same update on `gpt-6-sol`, `gpt-6-luna`, or `gpt-6.1-terra` is prepended, subject to the same configuration requirements

#### Scenario: Incompatible update combinations
- **WHEN** a GPT-6 request specifies `reasoningEffortUpdate` together with `reasoningMode: pro`, a present automatic `contextManagement` value, or `truncation: auto`
- **THEN** no configuration update is sent and an `unsupported` `reasoningEffortUpdate` warning explains the conflict

#### Scenario: Trigger follows stateless history and current prompt
- **WHEN** a generate or stream request contains compaction history, a user turn, and `compactionTrigger: true`, optionally with `reasoningEffortUpdate`
- **THEN** the trigger is the final Responses input item after all converted prompt items; any eligible update is first
- **AND** the input history and reused call options remain unchanged

#### Scenario: Disabled trigger retains existing request
- **WHEN** `compactionTrigger` is absent or false
- **THEN** the request contains no compaction-trigger item, including on pre-GPT-6 models

### Requirement: Model capability gating

Capabilities SHALL follow upstream getOpenAILanguageModelCapabilities model-ID matching. Reasoning models SHALL strip temperature/topP with unsupported warnings unless effective effort (last input update, else request effort) is none and non-reasoning parameters are supported. Non-reasoning models SHALL warn on reasoningEffort/reasoningSummary. Unsupported serviceTier flex/priority SHALL be stripped with warning.

#### Scenario: Temperature stripped on reasoning model
- **WHEN** the model is a reasoning model and `temperature` is set
- **THEN** the request omits `temperature` and emits an `unsupported` warning

#### Scenario: Non-reasoning parameter support
- **WHEN** capabilities are resolved for listed models, dated snapshots, unlisted IDs, and Mantle-prefixed IDs
- **THEN** only models whose catalog row explicitly enables sampling at reasoning effort none SHALL support non-reasoning parameters; GPT-5.2-pro, GPT-5.4-pro, chat-latest and generic reasoning rows SHALL NOT infer this capability from a version number

#### Scenario: Positive configuration update restricts sampling
- **WHEN** a `gpt-6-sol` request sets reasoning effort `none`, a positive `reasoningEffortUpdate`, temperature and topP
- **THEN** the request prepends the configuration update, keeps reasoning effort `none`, omits `temperature` and `top_p`, and emits `unsupported` warnings for them
- **AND** a positive request effort with a `none` update retains `temperature` and `top_p` without warnings

#### Scenario: Flex tier unsupported
- **WHEN** `serviceTier == flex` on a model that does not support flex processing
- **THEN** the request omits `service_tier` and emits an `unsupported` warning

### Requirement: OpenAI GPT-6 unsupported request fields

Models whose catalog row requires non-reasoning for logprobs SHALL omit requested logprobs and the message.output_text.logprobs include with the canonical unsupported warning unless effective effort is none and the row supports non-reasoning sampling. Legacy promptCacheRetention SHALL be controlled independently by the row's retention capability, with the canonical unsupported warning when omitted.

#### Scenario: Independent configuration and retention support
- **WHEN** gpt-5.6 receives reasoningEffortUpdate high and promptCacheRetention 24h
- **THEN** it SHALL retain both the configuration update and cache retention
- **AND** gpt-6-sol and unlisted reasoning IDs SHALL omit legacy retention with the canonical unsupported warning

#### Scenario: Generic reasoning logprobs restriction
- **WHEN** gpt-5.99 or o99 receives logprobs and its include at positive effort
- **THEN** both SHALL be omitted with the canonical unsupported logprobs warning

#### Scenario: Mantle retention remains accepted
- **WHEN** a Mantle-prefixed model requests legacy prompt cache retention
- **THEN** it SHALL retain the existing endpoint behavior independently of native catalog rows

#### Scenario: OpenAI GPT-6 unsupported request fields
- **WHEN** a GPT-6 reasoning model at effective effort low requests logprobs, its include and legacy promptCacheRetention
- **THEN** it SHALL omit all three with canonical unsupported warnings
- **AND** listed GPT-5 models and Mantle-prefixed models SHALL retain their existing legacy retention behavior

## ADDED Requirements

### Requirement: Responses advisory catalog IDs

ModelIDs SHALL return a sorted defensive copy of IDs advertised for Responses by the registered upstream language catalog. Constructors SHALL continue accepting arbitrary IDs.

#### Scenario: Chat-only preview IDs are not advertised
- **WHEN** ModelIDs is called
- **THEN** it SHALL omit the six gpt-4o audio/search preview IDs that upstream advertises only for Chat

### Requirement: Independent Responses service tiers

The provider SHALL gate service tiers using the resolved row's explicit flex and priority capabilities, preserving canonical warnings for unsupported tiers.

#### Scenario: Nano priority is supported
- **WHEN** gpt-5-nano or gpt-5.4-nano requests priority processing
- **THEN** the serialized request SHALL retain service_tier priority without warning
