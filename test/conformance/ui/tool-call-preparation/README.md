# Tool call preparation UI fixture

This synthetic provider-independent model stream combines the invalid-input
repair and input-refinement cases in the pinned `ai@7.1.1` parser and stream-text
tests (`768cd3ac`). It is not a provider recording or a provider fixture.
The UI snapshot comes from running the registered TypeScript package: input
deltas retain the model's bytes while the finalized call and result use the
repaired, refined input.

Regenerate from `test/conformance/tools` after installing test dependencies:

```sh
pnpm exec tsx ../ui/tool-call-preparation/generate.mts
```
