## Context

The registered ai 7.0.179 baseline uses JSON.stringify for canonical primitives, UTF-16 key ordering, a distinct absent-title token in a fingerprint object, and JSON.stringify for the v1 approval tuple. The Go SDK retains exact numbers when validating schemas and passes raw JSON to tool validators and executors.

## Decisions

- **Fingerprint the same fields.** Retain description tagging, default schema, and absent-title behavior. Match TypeScript string and key ordering for Unicode scalar values. Use ECMAScript number spelling only when its decimal value equals that of the input lexeme. Compare significant digits and decimal exponent without computing powers of ten. Do not round schema bounds or constants into identical digests, or silently replace malformed Unicode in tool definitions.
- **Correct the v1 tuple only.** Encode real U+2028/U+2029 as characters and literal backslash sequences as escaped backslashes. Keep existing Go input hashing, so numeric spellings and distinctions already bound by a signature do not become interchangeable. The TypeScript and Go v1 envelopes agree for normal Unicode, but their input digests need not. Keep the same HMAC, base64url representation, and newline-free legacy fallback. Do not verify the faulty v1 payload or try a second input digest.
- **Require trusted migration.** An unchanged fingerprint byte sequence retains its digest; an affected tool can appear changed even if its definition did not change. Regenerate from a trusted stored definition, or review the current definition before trusting a replacement. Delimiter-free legacy approvals are unaffected. Old Go v1 approvals whose tuple fields include literal backslash-u2028 or backslash-u2029 must be reissued and approved again; never re-sign untrusted history.

## Evidence

Compare exact canonical bytes, SHA-256 digests, and v1 HMACs with independently generated vectors from the pinned TypeScript source. Test approval rejection across digest profiles, retain fixed positive v1 and legacy controls, and show precision loss rejected rather than masked as unchanged tool definitions.
