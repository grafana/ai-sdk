# Merged library authorization

This read-only command consumes evidence for exact merged Go module candidates.
It does not create tags or GitHub Releases.

## Retained PR readiness evidence

A successful library readiness check writes `library-readiness.json` after its
final live metadata/base recheck. Ordinary source PRs emit no record. Validation
removes any stale output first, so a failed or ordinary run cannot reuse an old
record. The workflow uploads only after success, using the artifact name
`library-readiness-<run-id>-<attempt>` and 90-day retention.

Schema version 2 records canonical repository identity, PR number, components and
versions, release head, tested base, test-merge SHA and complete tree SHA. It also
records SHA-256 digests of the exact UTF-8 PR title/body, the base tooling revision,
readiness workflow blob, and GitHub run ID/attempt. It includes no credentials.
The tooling revision is the base because the validated release footprint permits
only the component changelog and manifest to differ from it.

An artifact is not a publication token. Later authorization must obtain it from
the successful canonical workflow/run/attempt and verify its contents against Git
objects, live PR metadata and the actual squash tree. Missing or expired evidence
blocks authorization; old console output or a locally edited JSON file does not
substitute. Existing PRs need fresh readiness evidence before merging under this
contract. Previously merged candidates require an explicit recovery disposition.

## Read-only merged-candidate report

From a clean trusted checkout with the locked dependencies installed:

```bash
npm ci --prefix release/tooling --ignore-scripts
GH_TOKEN="$(gh auth token)" node release/tooling/authorize.mjs . > /tmp/root-authorization.json
```

Omit `.` to inventory all configured components. The credential needs repository,
Actions and PR read access. The API transport permits only reads; artifact download
uses a separate bounded GET from a GitHub-issued storage URL without forwarding the
API credential. No token is passed to candidate build/test processes.
GitHub API reads request connection closure: synchronous library validation can
otherwise leave a server-closed pooled socket pending in the client event loop,
causing the final metadata reread to fail. This adds no retries or write access.

Discovery uses release-please **17.6.0** `Manifest.buildReleases()` with a frozen,
fully paginated merged-PR iterator. It does not inherit the upstream 200-PR scan
limit or call `createReleases()`. Main/config changes during discovery abort the
run without an approved subset. Candidates arriving afterward require another run.
Labels aid discovery but do not authorize a release. Duplicate component/tag claims
are blocked. The report includes `publicationEnabled: false`, the trusted tooling
revision and one approved/blocked result per frozen candidate. Blocked selections
produce exit code 1 without discarding other candidates' results; an empty inventory
succeeds with no candidates. Unknown components and incomplete discovery fail.

For each library the authorizer requires:

1. Canonical repository and immutable release App identity, a verified signed
   release head, and a merged non-draft PR with one squash parent.
2. A successful readiness record bound to that exact head, base, tree, title and
   body. The squash parent must equal the tested base; its entire tree must equal
   the reconstruction of that base and release head. Versions, tags and generated
   changelog content must agree. Only the manifest, released changelogs and
   first-party requirement lines set to the manifest versions may change.
3. A completed canonical `ci.yml` main-push run at the squash SHA, with successful
   `ci`, `race`, `docs-lint`, `module-resolution`, `parity-baseline`,
   `integration-test` and `conformance-test` jobs. A later SHA or a cancelled run
   cannot substitute. Failed image/publication jobs do not replace these source
   results. The PR and squash SHAs are different Git objects.
4. Every first-party requirement of the selected library is a canonical tag that is
   an ancestor of the immutable squash parent, or a library released by the same
   squash. A library whose co-released prerequisite is blocked is blocked as well.
5. Final rereads of live PR metadata, source/readiness runs and attempts, artifact
   identity, target-tag/release absence and canonical ancestry. Later unrelated
   main commits are allowed; altered candidate/evidence or tags are not.

The run and job metadata fields were checked against canonical PR #469 runs
`39817055944` and `39817055990`: job `head_sha` identifies the PR head, and closed
PR runs can have an empty `pull_requests` array. Authorization binds the retained
PR number to canonical PR metadata and the authenticated run's exact head instead
of relying on that mutable array. GitHub Actions check-suite App ID is `15368`.

Validation uses a detached temporary checkout and removes it afterward. The
candidate's copies of policy, consumer harnesses and authorization scripts are not
executed as the trusted validator. Validation reads Git objects and parses `go.mod`
files; it does not build or test candidate code, which the squash revision's source
CI covers. The restricted child environment excludes tokens and Python/Node/Git
injection variables.

## Failures and evidence limits

Missing/expired artifacts, skipped or failed required jobs, proxy outages, unsigned
heads, edited release metadata and unsupported merge history block the affected
candidate. Retrying is read-only. If a tag or GitHub Release already exists, even
at the expected revision, this command blocks. The [publication integration](PUBLICATION.md) has
a separate matching-state recovery path.
When a mixed PR stays pending, this read-only report can still flag a newer
version of a component as ambiguous. Only the publisher's recovery path can
revalidate whether the older version was already exactly published.

Gateway module candidates use the same evidence and also require the successful
`Test AI Gateway source` job at the squash SHA. Plugin validation and catalog
results do not authorize or block Go module publication. Historical candidates
without retained evidence are not automatically grandfathered into authorization.

An approved result is not standing permission to publish. The publisher must
revalidate and use the same frozen candidate; a handwritten report, a later rescan
or the stock unrestricted publication action cannot replace that boundary. The separate publication command defaults off and requires explicit activation. #245 and #468 remain open.

## Regression evidence

`npm test --prefix release/tooling` exercises the pinned discovery builder with
mocked GitHub reads, provenance checks, mutations during validation, bounded artifact
downloads and independent decisions. Python release tests exercise real Git test
merges/squashes, stale evidence, generated footprints and selected graph failures.
They do not claim live App signature or release-publication evidence.

Required source CI continues to
run ordinary integration and conformance jobs.
