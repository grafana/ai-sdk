## Context

Fresh main 6b91ca73 has no tool-level metadata. The pinned ai 7.1.1 stream-language-model-call, parse-tool-call and execute-tool-call propagate tool.metadata separately from providerMetadata; provider-utils 5.0.88 defines it as JSONObject. Core orchestration and frontend interop are mixed coverage surfaces in PARITY.md.

## Goals / Non-Goals

**Goals:** Preserve application attribution on input, accepted/rejected calls, local success/error/preliminary output, matching provider results, step content and assembled UI parts. Never add attribution to model requests.

**Non-Goals:** Provider protocol extensions, metadata validation policy, metadata on approval/denial events, live provider recordings, upgrading the baseline.

## Decisions

- Add Tool.Metadata and TypedToolDef.Metadata as json.RawMessage containing a JSON object; add ToolMetadata to core call/result/content and relevant stream types. This matches existing UI ToolMetadata representation and avoids converting JSON values. Callers provide valid objects, as with existing opaque JSON fields.
- Resolve metadata from the effective step ToolSet at the call/input start. Results copy the recorded call metadata, including provider-executed results associated with a configured tool. Unregistered provider tools have no application metadata.
- Application metadata wins for input UI chunks; when absent retain the existing providerMetadata["toolMetadata"] fallback for compatibility. Keep this fallback an input-only Go extension; do not promote provider metadata into application result metadata.
- Retain tool metadata on public result/content types, but project model messages and provider tool definitions using their existing allowlisted fields. Approval resumption uses the current configured tool metadata because model messages intentionally omit it.

## Risks / Trade-offs

- Raw JSON allows invalid caller input → document the object contract and exercise empty and nested objects; no new error policy.
- Independent result paths can drop fields → table tests cover validation, execution, output conversion, preliminary output, configured/unknown provider tools, and content.
- Existing Go fallback differs from upstream → document the compatibility deviation and precedence; synthetic tests make no live-provider claim.
