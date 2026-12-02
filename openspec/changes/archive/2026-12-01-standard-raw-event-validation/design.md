## Context

The registered Vercel Gateway client filters raw parts by `includeRawChunks`; it does not project credentials in native provider values. That check belongs to the Gateway before disclosure.

## Decisions

Use the default `jsontext.Value.IsValid` to validate one complete value, including UTF-8, decoded member uniqueness at all depths, and escaped Unicode scalars. This replaces the syntax check, explicit UTF-8 pass, and duplicate-member walk. Dropping an unpaired escaped surrogate is intentional at this boundary, not a change to ordinary JSON decoding.

Keep the standard `encoding/json` decode with `UseNumber`: decoding into `any` with v2 would convert numbers to floating point. Return the existing trimmed bytes if no credential projection is needed; use the existing encoder otherwise.
