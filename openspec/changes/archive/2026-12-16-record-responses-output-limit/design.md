## Context

The upstream provider fixture set has no recorded Responses stream ending in
`response.incomplete`. The official OpenAI Node SDK can resolve a final response
after missing an event, so `finalResponse()` alone cannot establish validity.

## Goals / Non-Goals

Provide tooling to acquire one exact output-budget-limited model exchange and
replay it without provider credentials. Do not add a route, a new required SDK
matrix, or corpus inputs. The first real exchange and its verification are
separate; no live evidence ships with the tooling. A later mounted test can use
the same capture and apply its own route-specific comparison.

## Decisions

- Reuse the guarded official acquisition proxy and staging path. Admit one
  fixed public request against the OpenAI Responses HTTPS path and check status,
  SSE framing and completeness before publishing. Discard provider response
  headers and validate and screen the native body, including assembled text,
  before handing it to the loopback SDK.
  The native dial follows the host's standard HTTPS policy and does not fall
  back to another route; payload preflight is not a connectivity test. The
  SDK talks only to loopback and receives a separate local-only bearer token.
  The recorder, not the SDK, holds the provider credential and uses it only on
  the validated native HTTPS request. The acquisition record binds the version,
  request, SDK observation and exact native bytes by digest.
- Compare an independently projected native SSE lifecycle with SDK iterator
  events, text snapshot callbacks and its final typed response. An application
  response can be `incomplete` while its HTTP exchange is complete. Zero
  observed text does not become a synthetic text observation. The direct case
  requires explicit terminal output and contiguous native event numbers from
  zero. An item marked incomplete need not have emitted close events if its
  observable content matches the terminal.
- Make direct replay explicit and check the acquired fixture in the inventory
  when present. No generated expectations can silently repair stale acquisition
  evidence.

## Risks / Trade-offs

Unexpected provider event shapes are rejected rather than normalized into this
single-case text profile. A provider or transport failure leaves no fixture;
only a separately approved real call can supply the first acquisition.
