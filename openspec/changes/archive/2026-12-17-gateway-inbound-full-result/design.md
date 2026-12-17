## Context

The existing inbound rows check a subset of Chat and Messages results against an acquisition projection. Direct and mounted SDKs already use loopback replay with pinned clients.

## Goals / Non-Goals

Catch dropped or changed fields and events without deriving expectations from Gateway output. Keep acquisition and native request checks unchanged. Do not change API adapters or the fixtures.

## Decisions

- Use the same SDK for each direct/mounted comparison so differences between SDK versions and languages are not mistaken for Gateway behavior. Retain unknown fields exposed as SDK JSON and compare array order and field presence.
- Keep the saved Node projection and direct acquisition audit separate from full comparison. No new snapshots or authoring workflow.
- Validate mounted Chat bytes at the SDK's HTTP boundary without buffering delivery to the client. Use the published schema nearest the pinned OpenAI Node release at or before its release date. No usable published runtime schema was found for the pinned Messages SDK, so Messages only has SDK comparison.
- Report differences with the exchange and field path. Any intended deviation must be explicit and justified; a general schema allowance for additional properties does not exempt added keys from comparison.
