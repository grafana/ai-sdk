## Why

Gateway's local replacements let it build against the SDK in the same checkout, but Go ignores those replacements when Gateway is a dependency. Publish `github.com/grafana/ai-sdk/ai-gateway` with released first-party requirements so a separate distribution can import it without local replacements.

## What Changes

- Include Gateway in the shared release-please PR when explicitly enabled and release-worthy. The existing requirement rewrite covers `ai-gateway/go.mod`; local replacements remain in Git.
- Authorize and publish Gateway through the existing Go-module pipeline, after its co-released prerequisites. Verify the published module through the public Go proxy, both as an external dependency and in a temporary copy with replacements removed.
- Replace the separate Gateway release PR and plugin-version coupling with a Go-module tag. Keep same-revision plugin CI on PRs and main and leave dev catalog publication and ops promotion unchanged. No plugin packaging, signing, GitHub Release assets or catalog publication from module tags.
- Replace the old release variable and staged modes with one activation value, `RELEASE_MODE=all`, and document the cutover. This change does not alter settings, tags, generated versions or changelogs, and adds no reverse dependency on Gateway from an SDK module.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `multi-module-release-management`: Shared Go-module release, mode selection, independent authorization/publication and public-proxy verification.
- `candidate-source-ci`: Keep same-revision plugin validation on PRs and main, not on Gateway module tags.
- `providerwire-v4-http-contract`: Clarify the consumable Gateway module contract without changing the repository's one-way AGPL module boundary or the ProviderWire protocol.

## Impact

Release-please config, preparation, readiness, authorization, verification, and release runbooks. The Gateway Go API, protocol behavior, licenses and catalog workflows do not change. Release owners must approve the change from the separate application contract and stage the new activation variable before merging.
