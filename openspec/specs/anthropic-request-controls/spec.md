# anthropic-request-controls Specification

## Purpose

Defines how call-level Anthropic options control caching, metadata, inference, and thinking on outbound Messages requests. These controls share the adapter across generate and stream and preserve the client’s intent without imposing a new inference default.

## Requirements

### Requirement: Call controls map to Anthropic request fields

The adapter SHALL accept global cache control, opaque user ID, inference speed, admission tier and inference geography in typed or raw Anthropic call options and map them to `cache_control`, `metadata.user_id`, `speed`, `service_tier` and `inference_geo` on generate and stream requests. Unset fields SHALL be omitted.

#### Scenario: The caller supplies an invalid control value
- **WHEN** a control has an invalid enum value or raw JSON includes a null or empty enum that upstream disallows
- **THEN** the provider SHALL reject the options before sending the request

#### Scenario: Caller sets global and block cache control
- **WHEN** the call configures global ephemeral cache control and a content part has its own cache annotation
- **THEN** the request SHALL carry both controls without counting the global control as a block breakpoint

#### Scenario: User ID presence is explicit
- **WHEN** metadata includes a user ID, including an empty string
- **THEN** the request SHALL carry that exact string as `metadata.user_id`
- **AND** metadata without a user ID SHALL NOT produce a metadata object

#### Scenario: Speed controls the beta independently
- **WHEN** speed is `fast`
- **THEN** the request SHALL carry `fast-mode-2026-02-01` once
- **AND WHEN** the speed is absent or `standard`
- **THEN** it SHALL NOT derive that beta from speed

#### Scenario: Admission tier differs between transports
- **WHEN** the direct Anthropic adapter receives `standard` or `priority`
- **THEN** it SHALL omit the tier with an unsupported-setting warning
- **AND WHEN** the Vertex adapter receives the same option
- **THEN** it SHALL keep the shared adapter's requested tier on the wire, without asserting live availability

### Requirement: Thinking controls activate their own betas

Generate and stream requests SHALL support adaptive thinking with updates display and with block binding. They SHALL also support binding without a thinking mode. Binding SHALL require an `error` or `drop_block` prefix mismatch behavior.

#### Scenario: Adaptive display and binding are combined
- **WHEN** adaptive thinking requests display `updates` and binding `drop_block`
- **THEN** the request SHALL carry both fields as `display` and `block_binding.prefix_mismatch_behavior`
- **AND** the headers SHALL carry `thinking-display-updates-2026-08-18` and `thinking-binding-controls-2026-08-01` once each

#### Scenario: Binding has no thinking mode
- **WHEN** a call configures only block binding
- **THEN** the request SHALL carry `thinking.block_binding` and the binding beta without setting a thinking type

#### Scenario: An inactive mode ignores block binding
- **WHEN** thinking is disabled, uses a budget, or runs only between tools
- **THEN** the provider SHALL ignore block binding without deriving the binding beta
