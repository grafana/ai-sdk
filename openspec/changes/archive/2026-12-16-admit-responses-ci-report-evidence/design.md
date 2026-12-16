## Context

The 16 December Gateway compatibility plan permits admission of the published #1257 summary above #1255/#1258, independently of the native stack. The producer verified raw native and SDK observations in CI and intentionally discarded them before uploading a body-free summary.

## Decisions

- Use opt-in v2 with separate results for the existing inbound recheck and the Responses CI summary. The completed Direct job can stand on its own while the overall workflow is still running; that does not confer a workflow or inbound pass.
- Pin the first audited source, checkout, public attempt, job and artifact digest. Reuse public evidence discovery and same-tree attribution, but do not dynamically trust an arbitrary candidate's summary. Check the strict completed-stream schema against the tested candidate's Git tree and compare per-case tapes, client pins, legs and refusal checks.
- Use separate future admission review for broader successful inventory and a distinct contract for terminal evidence. Do not reuse a prior pass for expiration, another attempt or a changed candidate.

## Risks / Trade-offs

- Public artifact retention limits re-generation; stable run, job and fixture locations let readers identify what was verified without serving as substitute proof.
- The reporter checks Git fixture content, not raw CI bodies. The public summary is a CI assertion about those observations, not an independent raw replay verification.
