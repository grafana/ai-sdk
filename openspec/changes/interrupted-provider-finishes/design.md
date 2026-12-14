# Design

## Context

The OpenAI Responses adapter, also used by Mantle, suppresses its EOF finish without a terminal event or stream error. Bedrock Converse distinguishes missing `messageStop` from a completion with an unknown raw reason, but currently treats a clean frame boundary as a decode failure. The registered upstream models default to `interrupted` in both cases.

## Goals / Non-Goals

- Preserve the providers' observed lifecycle and report one final reason without fabricating a completed block.
- Leave core orchestration, Gateway projections, setup retry eligibility, and stream framing unchanged.

## Decisions

- Default each provider's accumulated finish reason to `interrupted`. An explicit terminal response or provider exception sets the actual reason; a frame decode failure still follows the transport error path. This avoids inventing a terminal provider event or treating an incomplete frame as a clean EOF.
- Use the existing finish flush. It preserves metadata and usage even when completion never arrives, and does not promote incomplete input into a call.
- Exercise synthetic HTTP and Smithy-frame cases in focused tests because cutoff scenarios lack matching imported or recorded provider inputs. Verify the provider-to-UI path with the pinned TypeScript parser.

## Risks / Trade-offs

- Callers that depended on a missing finish or a retryable Bedrock error now receive a terminal interrupted result. Detect truncation through the unified finish reason. Genuine frame failures remain errors.
- The provider can finish with open content blocks. The existing core handling keeps visible output and stops local tools and follow-up steps; Gateway adapter behavior is not expanded here.
