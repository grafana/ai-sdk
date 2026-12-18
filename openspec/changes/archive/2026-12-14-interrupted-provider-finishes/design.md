# Design

## Context

The OpenAI Responses adapter, also used by Mantle, suppresses its EOF finish without a terminal event or stream error. Bedrock Converse distinguishes missing `messageStop` from a completion with an unknown raw reason, but currently treats a clean frame boundary as a decode failure. The registered upstream models default to `interrupted` in both cases.

## Goals / Non-Goals

- Preserve the providers' observed lifecycle and report one final reason without fabricating a completed block.
- Leave core orchestration, ProviderWire projection, setup retry eligibility, and stream framing unchanged.
- Keep native Gateway interruption on the upstream-failure path, without presenting it as a successful completion.

## Decisions

- Default each provider's accumulated finish reason to `interrupted`. An explicit terminal response or provider exception sets the actual reason; a frame decode failure still follows the transport error path. This avoids inventing a terminal provider event or treating an incomplete frame as a clean EOF.
- Use the existing finish flush. It preserves metadata and usage even when completion never arrives, and does not promote incomplete input into a call.
- Native Chat Completions, Messages, and Responses use the existing interruption-aware lifecycle validation, which permits only otherwise valid interrupted finishes to leave open blocks. These adapters emit their existing upstream-failure error if the interruption abandons open blocks or terminates the provider stream. Responses emits `response.failed` with `upstream_error` without synthesizing item completion. Messages can still project a healthy later segment after an interruption with no open blocks; Chat and Responses do not support another segment. Invalid finishes, unfinished tool previews, and decoder errors keep their existing paths.
- Response inspection still runs before adapter encoding and can deny an otherwise valid interrupted finish. Extension observation records the provider lifecycle, not the native adapter's error projection.
- Exercise synthetic HTTP and Smithy-frame cases in focused tests because cutoff scenarios lack matching imported or recorded provider inputs. Verify the provider-to-UI path with the pinned TypeScript parser.

## Risks / Trade-offs

- Callers that depended on a missing finish or a retryable Bedrock error now receive a terminal interrupted result. Detect truncation through the unified finish reason. Genuine frame failures remain errors.
- The provider can finish with open content blocks. The existing core handling keeps visible output and stops local tools and follow-up steps.
