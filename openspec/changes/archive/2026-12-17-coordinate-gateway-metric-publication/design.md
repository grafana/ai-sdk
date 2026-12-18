## Context

A stack can have concurrent providers in one process or across many replicas. Its cumulative stream must survive replacement without exposing the number of producers to customers.

## Goals / Non-Goals

Keep database work off inference, preserve acknowledged increments, publish committed state after producers exit, and bound contention, authorization and recovery. Production provisioning is outside the change.

## Decisions

- Difference complete SDK collections against the last committed snapshot. Commit increments, producer sequence and aggregate together. Only uncertain commits use immutable retries. A schema fingerprint protects histogram boundaries.
- Keep one transaction boundary per verified destination. Retain a bounded set of dimensions and merge excess series into an overflow aggregate. A publisher discovers work from stored metadata, verifies current policy and destination, reserves a snapshot and releases database locks before OTLP.
- Distribute publication by shard. Use database time for ownership and per-destination publication spacing. A replacement can read committed state without a live recording provider. Keep producer and lease identifiers private.
- Keep single-process memory disposable. Never switch an active shared stream to independent exporters on storage failure.

## Risks / Trade-offs

A crash before commit can lose increments. Ambiguous retries and pending series expire. A lease cannot recall bytes already sent to a receiver. Hot destinations serialize updates. Operators must verify contention, authorization across re-enablement, retention and active series before broad deployment.

## Migration Plan

Provision a fresh schema before activation. Keep a common store and shard count for the domain. Quiesce the previous writers before starting a new generation. To roll back, stop shared publication before restoring a previous writer and isolate its state from subsequent activations.
