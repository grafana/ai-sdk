## Baseline and scope

The provider-contract row of the coverage map (`test/conformance/PARITY.md`) is mixed. The registered reference is Vercel `0411a13df36b20bf6c67c82c1056e99d0e48257b` (`ai@7.0.183`, `@ai-sdk/provider@4.0.39`). Its provider types distinguish tagged prompt file data, generated data/URL files, system strings, prompt tool outputs under `value`, and generated calls with JSON-encoded string input. Prompt tool-call inputs are values, not generated-call strings. The Go readers in scope adapt historical representations for local use; TypeScript need not accept the legacy forms.

## Decisions

- Preserve the existing narrow adapters, without teaching the current HTTP DTOs any legacy forms. Document supported input separately from lenient or lossy decoding of malformed data.
- Keep canonical JSON members and value types, including presence and exact inner tool-input text. Do not specify JSON object member order.
- Put the read/write and evidence inventory in the provider-author guide. Verify with independent literal Go fixtures and the installed exact-version TypeScript shape check. No provider recording or fixture regeneration: there is no native provider or frontend behavior change.

## Migration and evidence

The historical codec archives record emission and read compatibility. In-repository replay expectations prove a test consumer only; public Go JSON methods can be called by application storage code that we cannot inventory. Do not infer absence from a lack of known production readers. No deadline, automatic rewrite, or version bump. Before approving any removal, inventory the affected versions and persisted readers, document transformations and lossy cases, and select a breaking release boundary with a rollback path.
