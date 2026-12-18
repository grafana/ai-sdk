## Why

Gateway can resolve and revoke customer telemetry delivery authority, but has no concrete exporters or consumer for the deployment's write credential.

## What Changes

- Read the dedicated write credential from a configured file at Cloud Gateway startup.
- Compose per-stack trace and metric OTLP/HTTP pipelines with the settings resolver, controller and send gate.
- Constrain outbound observations to an explicit metadata profile. Route recording and Cloud acceptance remain follow-up work.
