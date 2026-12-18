## Design

Split at the first comma and expose the raw media header, payload and terminal marker. Do not decode, validate MIME syntax, trim the URL or perform I/O in the parser. Keep the marker's original spelling and whitespace so callers retain existing admission rules. Payload escapes use path unescaping, which does not treat a literal plus as a space.

| Caller | Policy |
|---|---|
| User UI file | Preserve the existing lowercase named base64 branch, explicit media type precedence and selected empty data; unescape escaped base64 without adding base64 validation. Leave all other URLs alone. |
| Compatible Chat | Keep the existing header media token for routing, reject unsupported concrete types before decoding, and preserve the original image URL after the existing subtype checks. For text/audio/PDF, unescape and interpret a bare case-insensitive marker as base64, retaining raw marked data if unescaping fails. Otherwise unescape literal bytes, including trailing spaces. |
| Generated file | Keep encoded and decoded caps, cancellation, and HTTP admission, redirect and DNS rules. Preserve padded/unpadded base64 and opaque media headers. |
| Agent Observability | Keep existing MIME and payload validation (including rejection of CR/LF in base64), trim behavior and skip rules. Never fetch. |

## Registered reference

At `0411a13df36b20bf6c67c82c1056e99d0e48257b` (ai 7.0.183), prompt conversion splits on all commas and labels the second component base64 even without a marker. Preserving the URL arm and, at the compatible inline boundary, using the actual encoding is an intentional deviation to prevent byte changes. Core retains its previous marker spelling and media precedence. The pinned Compatible adapter (3.0.96) forwards image URL arms and rejects audio/PDF URL arms. Go intentionally keeps its existing handling for inline audio/PDF carried as data URLs; ordinary audio/PDF URLs are still unsupported.

Synthetic Go request capture and pinned npm-package tests cover the boundary without claiming live provider acceptance. No imported or recorded fixtures need changes.
