# OpenAI language catalog evidence

`capabilities.json` is a deterministic export of the registered
`@ai-sdk/openai@4.0.125` catalog at Vercel commit
`71aa4dd03a840c9a98bc7426402a96fb9fe147c2`. The generator evaluates
`packages/openai/src/openai-model-catalog.ts` directly, using Node's TypeScript
stripping. Its source and capability tests are identical to the issue's
`0411a13df36b20bf6c67c82c1056e99d0e48257b` reference.

Regenerate from a local Vercel AI checkout containing the registered commit:

```sh
node --experimental-strip-types providers/openai/testdata/model-catalog/generate.mjs /path/to/vercel-ai
```

The fixture covers all 80 declared language IDs, one additional dated variant
of each, and 15 generic or adversarial IDs. It exports the ten capability fields
consumed by Go Responses and the 68 advertised Responses IDs. Date variants of
already-dated IDs deliberately verify that lookup removes only one suffix
before checking the complete listed catalog.

`TestModelCatalog_PinnedUpstream` checks the export against Go lookup and
`ModelIDs()`. Request tests separately verify serialized fields and exact
warnings; existing native conformance snapshots remain unchanged. This fixture
is catalog-source evidence, not provider event capture or proof of live API
acceptance. Mantle is a separate endpoint with its existing adaptation.
