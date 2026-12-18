# Go module publication

Publication defaults to disabled. The command and workflow require
`RELEASE_MODE=all`; see the [activation runbook](ACTIVATION.md).

## Candidate and write boundaries

The publisher discovers one frozen inventory using the existing
[merged candidate authorizer](AUTHORIZATION.md). It validates every selected
library before publishing, including retained readiness evidence, exact squash
source CI and first-party requirements, then publishes them in dependency order. A
library is tagged only after each co-released prerequisite was published in the
same run. It does not trust a saved authorization report or rescan for new
candidates. An unready provider does not prevent ready root from proceeding. Each
published GitHub Release triggers the separate release verification workflow, which
checks the new version as an external consumer through the public Go proxy; its
result never moves the tag. Gateway Go module releases follow the same path,
without plugin packaging, assets or delivery.
Duplicate component or tag claims block the affected candidates.

The writer permits only four operations for the current candidate:

1. Create its exact tag at its immutable squash SHA.
2. Create its release with the pinned builder's exact name, notes and prerelease
   flag, targeting that same SHA. Draft publication is unsupported.
3. Add `autorelease: tagged` to its PR, once every library of that PR is published.
4. Remove `autorelease: pending` from that PR after the tagged label exists.

Live metadata, source/readiness run attempts, artifact identity, canonical ancestry
and publication state are reread before every mutation. Existing tags are never
moved or deleted; existing releases are never edited. Tag and release creation are
verified afterward. A tag-create conflict is acceptable only if a fresh read proves
the exact intended target. API errors stop that candidate's remaining operations.
Other independently validated candidates retain their own outcomes.

The process rejects overlapping invocations and handles candidates sequentially.
The canonical workflow uses a non-cancelling concurrency group. This in-process guard does not coordinate arbitrary separate
processes. Canonical serialization and repository tag protections remain necessary
external boundaries; API checks cannot make separate GitHub operations atomic.
The publisher does not change protections or select its own release mode.

## Recovery

Every retry repeats authorization and selected-library validation. Missing or
expired evidence, failed required jobs, changed metadata or unavailable prerequisites
still block recovery. Historical candidates receive no automatic exemption.

| Observed canonical state | Permitted action after validation |
| --- | --- |
| No tag or release | Create exact tag, then release and labels |
| Exact tag, no release | Create missing release and finish labels |
| Exact tag and matching release | Finish missing lifecycle labels only |
| Conflicting tag, release metadata, or release without verifiable tag | Block without modifying that state |

Annotated tags must resolve to the candidate SHA through a bounded, acyclic chain.
Matching release metadata includes the target SHA, tag, name, notes, draft status
and prerelease flag. A timeout or lost response is ambiguous: do not retry a write
blindly in the same run. Start a new inventory/validation run and inspect canonical
state. Tests cover lost responses both before and after successful mutations.

Adding the tagged label before removing pending keeps unfinished work discoverable.
If pending was successfully removed but its response was lost, normal discovery no
longer selects that completed PR; its matching tag, release and labels already
exist. An explicitly supplied frozen candidate can also be revalidated without
repeating completed writes. The CLI accepts no saved inventory or report input.
The read-only authorizer continues to reject all existing tags/releases; only the
publisher has the matching-state recovery path.

Use the bounded publisher, not `Manifest.createReleases()`, which rescans candidates.

## Validation

`npm test --prefix release/tooling` tests actual pinned writer request payloads,
per-operation rechecks, independent outcomes, late arrivals, overlapping runs,
partial recovery, conflicting state and the disabled CLI. Python release tests
cover the shared Git/selected-library validator. No test creates a live GitHub tag
or release, and no generated version or changelog is edited by this integration.
