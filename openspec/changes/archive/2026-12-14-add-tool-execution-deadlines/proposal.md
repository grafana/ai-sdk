# Proposal

## Why

A slow local tool currently consumes the shared step or operation budget. Callers cannot give one execution a shorter deadline without canceling unrelated work, and a model output timer can still abort the operation after the provider response has ended.

## What Changes

- Configure a default local tool deadline and exact-name overrides for streamed, generated, and agent calls.
- Give each local execution its own cooperative deadline after admission, including resumed approved calls and streaming tools.
- Stop model output timers at the end of the provider response, leaving caller, total, and step cancellation in force.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `timeout`: Local tool deadlines, timeout scope, and model output timer boundaries.
- `streamed-tool-results`: Streaming-tool context and cancellation semantics.

## Impact

The root SDK timeout configuration and shared text orchestration change. No provider or Gateway API changes, no scheduler changes, and no guarantee of stopping a tool that ignores cancellation.
