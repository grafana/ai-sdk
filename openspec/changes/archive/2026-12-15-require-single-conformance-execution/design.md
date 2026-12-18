# Design

## Context

The two jobs use the same candidate checkout, native Go toolchain and build cache flavor. Both typecheck the same locked workspace package and run `go test` from `test/conformance` with `GOWORK=off`, `-mod=readonly`, `-tags conformance` and `./...`. Direct adds `-v` and propagates the task exit through its step summary. This is CI execution wiring only: the registered upstream comparator (`ai` 7.1.1, commit `768cd3ac4d4940cfe989a32d48dd3701d2ab835e`), replay inputs and expectations do not change.

## Goals / Non-Goals

Give the shared work one owner without changing test selection, job dependencies or reports. Do not move unique checks, tune caches, or infer a timing improvement.

## Decisions

After the existing Gateway dependency install, invoke the standalone harness wrapper's existing `test:gateway` package command directly, from the same directory. Keep the all-in-one developer task intact instead of adding a CI-only task or selector. Keep the Gateway job's later steps and the required `conformance-test` aggregate unchanged; no extra runner, wait or artifact handoff.

## Risks / Trade-offs

Without the tagged suite, compatible Go build objects may not be warm for later Vertex, packaging or inbound steps. Net time is unknown; compare this change in isolation before considering rollout.
