## Why

Overlapping Gateway replicas can collide on the same cumulative series. A unique ID per new provider also increases churn on quiet stacks. A single unchanged sample can look like fresh activity to consumers that fall back to the last value.

## What Changes

Isolate simultaneous writers, reuse clean idle identities, send an initial zero and reset quiet series independently. Retain the existing metric names, dimensions, classic histograms and authorization checks.

## Impact

Customer OTLP metrics incur an extra baseline request when new series appear. Consumers can see more resets. The change leaves generation records, traces and inference protocols alone.
