## Context

The Gateway runner reports execution facts in JSON and renders summaries for operators. CI currently uploads a standalone packaged ProviderWire report and a separate recorded inbound report. A fixture recording date or a successful upload cannot identify the candidate actually tested.

## Goals / Non-Goals

Preview one report without network access and without copying diagnostic contents. Distinguish recorded, independently matched, and unavailable facts. Do not add a registry, execute tests or clients from the preview, merge attempts, infer capability support, or publish results.

## Decisions

- Accept the existing standalone ProviderWire and recorded inbound report shapes, including filtered subsets. Require one explicit input report; reject other shapes. Use the existing discovery, selection, identity and reconciliation functions.
- Optionally bind offline evidence with caller-supplied CI identity, checkout tree, step result/time and a report digest. Check the candidate tree in local Git; a different checkout SHA with the same tree is not the same commit. Compare the report checkout and build stamps with the asserted checkout. Compare pins to the candidate manifests, and check that the fixture inventory comes from the candidate. Missing or contradictory evidence cannot provide a complete pass.
- Project only recognized inventory identities and typed facts. Check matching structured row artifacts and link only safe sibling files. Never consume summary Markdown, log prose, raw provider or SDK data, or arbitrary URLs as publication input.

## Risks / Trade-offs

Extracted artifacts must come from a trusted download; the preview checks consistency, not GitHub authenticity. The caller supplies run/attempt/step facts rather than the tool making online requests. Unsupported layouts or unavailable inventory fail closed instead of adding discovery or publication machinery.
