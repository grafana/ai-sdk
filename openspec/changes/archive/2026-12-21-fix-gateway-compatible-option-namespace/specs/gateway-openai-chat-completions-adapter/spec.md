## MODIFIED Requirements

### Requirement: Candidate-local Chat defaults

The adapter SHALL supply an execution.Translator per call, copying options
after request transforms and mapping Chat storage, strictness and explicit
parallel-tool settings for the host-provided native target. Responses and compatible attempts SHALL receive
storage false; omitted/null Chat strict SHALL mean false. The host SHALL
apply translation separately to physical attempts, re-check policy and native
options, and preserve calls without a translator.

#### Scenario: Backend-specific parallel settings
- **WHEN** parallel tool calls are explicitly disabled
- **THEN** translation supplies Responses `parallelToolCalls:false`, Anthropic
  `disableParallelToolUse:true`, or compatible `parallel_tool_calls:false`
  under the target namespace without mutating source options.

#### Scenario: Another protocol uses the model
- **WHEN** a call supplies no Chat translator
- **THEN** the host preserves its options without applying Chat defaults.

#### Scenario: Fallback after tenant defaulting
- **WHEN** a Chat call with tenant defaults falls back to a different native
  protocol
- **THEN** each attempt receives the same resolved generic settings and
  instructions, with its own native translation and no options carried over
  from the previous candidate.

#### Scenario: Compatible target namespace spelling
- **WHEN** a Chat call runs against an OpenAI-compatible target whose provider name is empty, `openai-compatible`, `custom-vendor`, `my_vendor` or `vendor.chat`
- **THEN** translation writes its defaults under `openaiCompatible`, `openaiCompatible`, `customVendor`, `myVendor` or `vendor`, and the compatible provider returns no deprecated provider-options warning.
