# Go module release activation

The release workflow runs only on canonical `main` pushes with
`RELEASE_MODE=all`. It publishes ready pending Go modules, including Gateway,
and prepares one shared release PR. The workflow skips the job for an unset
or non-matching value. GitHub compares strings without regard to case, so an
incorrectly capitalized value may start the job but fails the first step, before
minting an App token. The publisher also checks the exact value before reading
credentials or making network requests. Manual dispatch is not supported.

## Cut over without pausing releases

Release owners make these changes; the implementation does not change settings.
Review the offline preview, pending App PRs and existing protections first.

1. Before merging [the Gateway module release PR](https://github.com/grafana/ai-sdk/pull/1033),
   go to **grafana/ai-sdk → Settings → Secrets and variables → Actions →
   Variables** and create the repository variable `RELEASE_MODE` with value
   `all`. Keep `RELEASE_LIBRARY_MODE` at its current value. Current `main`
   does not read the new variable.
2. Merge the implementation PR. That push to `main` uses the new variable.
   Leave `RELEASE_TAG_RULESET`, the rulesets and App permissions unchanged.
3. Delete the old `RELEASE_LIBRARY_MODE` repository variable. Wait for the shared
   App release PR to refresh and pass current-base readiness before merging it.
   Do not dispatch the release workflow or create tags manually.

## Required protections

- Keep strict current-base checks and approval on `main`, squash-only merging,
  and the `PR_TITLE` / `PR_BODY` squash defaults. The release workflow verifies
  the required GitHub Actions checks and their App identity.
- With a merge queue on `main`, queue the shared release PR alone: nothing queued
  ahead of it, `main` unchanged since its readiness check, and nothing in its group
  after it. Authorization needs the squash parent to equal the validated base and
  a `push` CI run at the release commit, which a group landing several entries
  produces only for its last commit. `verifyProtections` asserts the strict
  current-base setting that a merge queue replaces; make it accept a merge queue
  rule before enabling `RELEASE_MODE=all` on a queued `main`.
- Keep the active tag ruleset covering all tags with no exclusions or bypass
  actors, restricting updates and deletions but not creation.
  `RELEASE_TAG_RULESET` records the reviewed ruleset's numeric `id` and exact
  `updatedAt` timestamp. A ruleset change requires separate review.
- Keep the release App installed only on `grafana/ai-sdk`. Its existing write
  permissions and broker binding are sufficient. Actions evidence uses a
  separate read-only workflow token.

The CLI reads repository merge settings with the existing release App token through
a read-only transport; the workflow token can omit those fields. Effective main
rules, tag rules and Actions evidence use the read-only workflow token. Missing or
incorrect merge settings block publication; no new token permissions are required.
The CLI reads effective main rules and the approved tag ruleset revision and
refuses before writes if its observable settings or revision differ. GitHub hides
`bypass_actors` from read-only callers, so the maintainer approval records the
no-bypass inspection; omission is not evidence of an empty list. If the API does
return bypass actors, any nonempty list is rejected. A changed ruleset requires
fresh review and an updated approval variable. It rereads protections before publication and
preparation mutations. Read/API failures block the run. No script changes rulesets.
The [GitHub rules API](https://docs.github.com/en/rest/repos/rules) defines the
inspection endpoints and rule fields.

## Release progression and verification

The workflow waits for source CI at its own main-push SHA and uses separate
exact-squash evidence for each merged candidate. It checks protections before
writes and publishes co-released prerequisites first. A merged pending component
suppresses its own next proposal; a shared release PR stays pending until all its
modules are published. If main advances while the workflow waits, the run can
publish its frozen inventory but skips preparation.

The dedicated App refreshes the shared release PR against current main, even
when the notes are unchanged. Preparation uses pinned release-please and ignores
the temporary `last-release-sha` override; actual releases delimit later notes
and `bootstrap-sha` remains the history boundary for never-published modules.

After the first Gateway module release, check the read-only Release verification
workflow. It builds a fresh external importer and builds and short-tests a copy
of the proxy-downloaded module without replacements. Same-revision CI does not
check source freshness against dependency tags; if the proxy verification fails,
investigate and fix forward with a new version. Existing dev and ops plugin
delivery is independent of release automation.

## Stop and recovery

Set `RELEASE_MODE` to anything other than `all`, or unset it, to stop future
release jobs for **all** modules. This does not cancel an in-flight run or undo
writes. Inspect any in-flight run before cancellation. To resume, restore
`RELEASE_MODE=all` and let the next reviewed main push run it.

A retry performs fresh validation and only the missing operations described in
[publication recovery](PUBLICATION.md#recovery). Never delete or move a published
tag. A run can fail after publishing its ready subset; inspect the per-candidate
report before retrying.
