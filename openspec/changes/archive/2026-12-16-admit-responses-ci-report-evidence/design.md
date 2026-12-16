## Context

The 16 December Gateway compatibility plan admits the published #1257, #1265 and #1266 producer shapes independently of the native stack. CI verified raw native and SDK observations and intentionally discarded them before uploading a body-free summary.

## Decisions

- Use opt-in v2 with separate results for the existing inbound recheck and the Responses CI summary. The completed Direct job can stand on its own while the overall workflow is still running; that does not confer a workflow or inbound pass.
- Fingerprint the Direct execution tree, including tracked setup and code executed before replay in the same job, excluding inert documentation and report-only changes. Bind the actual checkout and artifact identity/digest to the selected job's checkout/upload receipts, Actions metadata and the archive bytes. Same-repository reruns and new candidates using the reviewed producer are eligible; forks, canceled attempts, changed producers and missing proof cannot pass.
- Keep v1 same-tree attribution. The reviewed v2 terminal producer may use a different-tree GitHub merge: require its PR checkout receipt, a signed source, and verified GitHub merge parents resolving to the canonical base in attempt metadata, directly or through one GitHub base merge. Reconcile fingerprints and fixtures against the actual tested tree and never attribute its rows to the standalone head.
- Select a strict decoder by producer fingerprint because all three producer shapes label themselves version 1. Reconcile recorded tape hashes, SDK pins, legs, and refusal counts. For the terminal shape require the complete imported and synthetic matrix, with separate HTTP, SDK, wire and interruption evidence. Do not reuse a prior pass for expiration, another attempt or a changed candidate.

## Risks / Trade-offs

- Public artifact retention limits re-generation; stable run, job and fixture locations let readers identify what was verified without serving as substitute proof.
- The reporter checks Git fixture content, not raw CI bodies. The public summary is a CI assertion about those observations, not an independent raw replay verification.
