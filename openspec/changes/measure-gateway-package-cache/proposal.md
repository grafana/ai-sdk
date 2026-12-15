## Why

Packaged Gateway conformance builds both Linux backends. The serial lane restores a native build seed, while plugin packaging has a distinct trusted build seed. The impact of using a matching seed for packaging alone has not been measured.

## What Changes

- Provide one opt-in comparison of the unchanged serial workload, with a matching Go build-object seed used only for the fresh package build in the treatment.
- Restore the seed with the writer's exact path and cache version, isolate it before native restoration, and require complete, candidate-bound replay evidence.
- Keep production, release packaging, current required checks, replay topology, fixture inputs and client behavior unchanged. Do not save trial caches or reuse test outcomes.

## Capabilities

### Modified Capabilities

- `conformance-testing`: support an isolated package-input timing comparison with unchanged correctness gates.
