# Contributing to the Grafana AI SDK for Go

Thanks for your interest in contributing. We welcome everyone who wants to
contribute in a healthy and constructive manner, and we ask all participants to
follow our [Code of Conduct](CODE_OF_CONDUCT.md).

This SDK follows the design of [Vercel's AI SDK](https://github.com/vercel/ai)
and stays wire-compatible with its TypeScript frontend hooks. That single
constraint shapes most of this guide. Two conventions are unusual enough that
it's worth reading them before you write code:

- **[Upstream parity](#upstream-parity-with-the-vercel-ai-sdk)** — correct
  behavior is defined by a registered upstream baseline, not by what looks most
  natural in Go.
- **[Spec-driven development](#spec-driven-development-with-openspec)** —
  non-trivial changes are planned as an OpenSpec change, and CI checks it.

For build/test commands and code style, see [AGENTS.md](AGENTS.md). It is written
for AI coding agents but is the most complete reference for humans too.

## Table of contents

- [Getting help](#getting-help)
- [Before you contribute](#before-you-contribute)
- [Ways to contribute](#ways-to-contribute)
- [Development setup](#development-setup)
- [Upstream parity with the Vercel AI SDK](#upstream-parity-with-the-vercel-ai-sdk)
- [Spec-driven development with OpenSpec](#spec-driven-development-with-openspec)
- [Testing](#testing)
- [Documentation: where things go](#documentation-where-things-go)
- [Submitting a pull request](#submitting-a-pull-request)
- [Releases and independent modules](#releases-and-independent-modules)
- [Dependency management](#dependency-management)
- [Reporting security issues](#reporting-security-issues)
- [License](#license)

## Getting help

Before opening an issue or a pull request, check whether your question has
already been discussed:

- [Open issues](https://github.com/grafana/ai-sdk/issues) and
  [pull requests](https://github.com/grafana/ai-sdk/pulls)
- [Grafana Labs Slack](https://slack.grafana.com/)
- [community.grafana.com](https://community.grafana.com/)

For "what are the options / what's the signature?" questions, the API reference
on [pkg.go.dev](https://pkg.go.dev/github.com/grafana/ai-sdk) is generated from
the source and cannot drift.

## Before you contribute

- Read the [Code of Conduct](CODE_OF_CONDUCT.md). All contributors are expected
  to follow it.
- **Sign the Contributor License Agreement (CLA).** Before we can accept your
  pull request, you must sign the
  [Grafana Labs CLA](https://grafana.com/docs/grafana/latest/developer-resources/contribute/cla/).
  Follow the CLA Assistant prompt on your pull request if you haven't signed it.
- Search [existing issues](https://github.com/grafana/ai-sdk/issues) so you
  don't duplicate work already in flight.
- **Sign your commits.** All Grafana Labs repositories
  [require signed commits](https://docs.github.com/en/repositories/configuring-branches-and-merges-in-your-repository/managing-protected-branches/about-protected-branches#require-signed-commits).
  Unsigned pull requests are rejected, including those authored by agents. See
  [about commit signature verification](https://docs.github.com/en/authentication/managing-commit-signature-verification/about-commit-signature-verification).
- For a substantial change, open an issue first. Design discussion is much
  cheaper than a rewrite, especially where upstream parity is involved.

## Ways to contribute

- **Report a bug.** Open an [issue](https://github.com/grafana/ai-sdk/issues/new)
  with a reproduction. If the bug is a behavioral difference from upstream, say
  which upstream package and version you compared against — that turns the
  report directly into a conformance fixture.
- **Request a feature.** Open an issue describing the use case. If upstream
  already has the feature, link to its implementation.
- **Fix a bug or implement a feature.** Follow
  [spec-driven development](#spec-driven-development-with-openspec) for anything
  beyond a small, self-contained fix.
- **Add or improve a provider.** Provider modules live under
  [`providers/`](providers) as separate Go modules. See
  [docs/providers/](docs/providers) and the
  [parity rules for the provider layers](#the-coverage-map-and-the-layers).
- **Add or improve middleware.** See [`middleware/`](middleware) and
  [Writing middleware](docs/middleware/writing-middleware.md).
- **Improve the docs.** See
  [Documentation: where things go](#documentation-where-things-go).
- **Add a runnable example.** Self-contained Go modules under
  [`examples/`](examples).

## Development setup

### Prerequisites

Tooling is pinned by [mise](https://mise.jdx.dev/) in [`mise.toml`](mise.toml) —
Go, Node, pnpm, Python, `golangci-lint`, the OpenSpec CLI, and
`markdownlint-cli2`. You do not need to install those yourself.

```bash
git clone https://github.com/grafana/ai-sdk.git
cd ai-sdk

mise trust   # trust the project config on first checkout
mise deps    # install test workspace dependencies
```

Run `mise tasks` to list every task.

### Module layout

The repository is a set of Go modules, not one. Provider modules, middleware
integrations, and the test harnesses have their own `go.mod`, so `go test ./...`
at the root only covers the root module.

```text
aisdk/                  root module — orchestration (StreamText, UIMessage, SSE, tools)
  provider/             provider interface and types (no dependency on the root)
  output/               structured output
  fallback/             model failover
  registry/             provider registry
  gateway/              provider-neutral model catalog
  middleware/           in-tree middleware; integrations are their own modules
ai-gateway/             Gateway Grafana app plugin, a separate module
providers/<name>/       one Go module per provider (anthropic, bedrock, openai, ...)
docs/                   concepts, guides, providers, middleware, best practices
examples/               outcome-oriented programs, one self-contained module each
test/                   shared integration, CLI, conformance, and TypeScript tooling
openspec/               specs and change proposals
```

### Everyday commands

```bash
mise run fmt            # gofmt -w . across modules
mise run vet            # go vet across modules
mise run lint           # golangci-lint across modules
mise run lint-docs      # structural + markdown style lint for docs
mise run build          # build all modules, including examples
mise run test           # all Go tests across all modules
mise run test-short     # skip integration/E2E tests
mise run check          # fmt + vet + lint + docs + tests
```

To run a single test, invoke `go test` in the right module directory:

```bash
go test -run TestStreamTextSingleStep ./...
cd providers/anthropic && go test -run TestBuildParams_SystemMessage ./...
```

## Upstream parity with the Vercel AI SDK

The Vercel AI SDK is the canonical reference for behavior, naming, and protocol
details. A change is "correct" here when it matches upstream behavior at the
registered baseline — not when it merely compiles and passes a hand-written
test.

Parity means matching **behavior, semantics, and wire format**. It does not mean
transliterating TypeScript. Use Go idioms — interfaces, channels, `error`
returns, functional options — and keep the observable behavior identical.

### The registered baseline

[`test/conformance/upstream.yaml`](test/conformance/upstream.yaml) pins the exact
upstream package versions this port is verified against, along with known gaps
and documented deviations. Always compare against those versions. Do not compare
local Go code against upstream `main`, the latest docs, or an arbitrary version
unless the task is explicitly a baseline upgrade — and if you can't find the
matching upstream source, say so rather than silently substituting a different
version.

### The coverage map and the layers

[`test/conformance/PARITY.md`](test/conformance/PARITY.md) is the coverage map.
It lists each parity surface with its layer, status (`automated`, `mixed`,
`manual`, `documented-deviation` or `gap`) and where its evidence lives. Start
there: it tells you what proof your change needs, because the required evidence
differs by layer.

Each kind of parity record has one home:

| Record | Home | Changes when |
|---|---|---|
| Surface, layer, status, evidence location | `PARITY.md` | A surface is added or removed, or its status or evidence location changes |
| Accepted deviation or support boundary | `upstream.yaml` `knownGaps`, or the owning `openspec/specs/` capability | A deviation is accepted, changed or removed |
| Actionable difference or missing evidence | `upstream-sync` issue | Work is found, refined or delivered |
| What each kind of evidence proves | [Conformance README](test/conformance/README.md#evidence-limits) | Rarely |
| Run-specific assessment and validation | The upgrade PR | Every upgrade |

Adding tests to an existing surface does not change `PARITY.md`. Do not add test
inventories, evidence narratives, dated assessments or copies of issue contents
to it.

| Layer | Typical proof |
|---|---|
| Core orchestration (`StreamText`, tools, output) | UI chunk snapshots (`expected.jsonl`) |
| Provider contract (`provider.LanguageModel`) | Shape report plus source comparison |
| Provider implementation (Anthropic, Bedrock, ...) | Provider request snapshots (`expected-requests.jsonl`) |
| Frontend interop | Hook-level integration tests against the real upstream client |
| Conformance harness | Regenerated fixtures |

Work is **parity-sensitive** when it touches stream parts, UI chunks, SSE
framing, provider messages, provider request conversion, tool orchestration,
output behavior, provider options, frontend interop, or conformance fixtures.

### Conformance-first TDD

When a bug can be reproduced by replaying recorded provider chunks or by
asserting the provider request, add or update the conformance fixture **first**,
watch the Go replay fail, then fix the implementation. For a new
parity-sensitive feature, record or import the upstream behavior alongside the
implementation so the fixture becomes the regression contract for the next
baseline upgrade.

Hand-written Go tests are still the right tool for local invariants, error
paths, and helpers that don't cross a provider or UI wire boundary.

### Classifying a difference

Every difference you observe against upstream must be classified as one of:

1. **Parity-preserving Go adaptation** — same behavior, idiomatic Go shape. Fine.
2. **Intentional deviation** — must be recorded in `upstream.yaml` `knownGaps`
   (or the owning capability spec) with a rationale.
3. **Implementation bug** — fix it, with a fixture where possible, or register
   the deferred correction in an `upstream-sync` issue.
4. **Coverage gap** — register actionable proof work in an `upstream-sync` issue;
   record an accepted boundary in `knownGaps`.

Silently diverging is the one option that is not available.

### Parity commands

```bash
mise run validate-parity-baseline   # metadata-only check of upstream.yaml
mise run parity-coverage            # validate fixture inventory and imports
mise run parity-provider-shape      # reject unapproved provider discriminator drift
mise run parity-check               # full check when changing committed parity behavior
mise run test-conformance           # replay conformance fixtures
mise run generate-conformance       # regenerate expected fixtures
```

Run `mise run parity-check` when you change committed parity behavior, and
`mise run validate-parity-baseline` for metadata-only changes. If your change
alters wire-format or provider-boundary behavior, consider whether
`expected.jsonl`, `expected-requests.jsonl`, or `expected-object.json` need to be
regenerated.

Treat pinned-version upgrades and parity matching as separate activities. The
[parity-upgrade skill](.agents/skills/ai-sdk-parity-upgrade/SKILL.md) provides the
decision matrix; the [tooling reference](test/conformance/UPGRADING.md) explains
commands, evidence and recording findings.

The pinned-version upgrade produces one PR: update a fixed coherent target, run
the tests/tooling, and comprehensively compare current Go behavior against that
reference. Include older gaps, not just the release delta. Resolve compatibility
blockers and register remaining actionable differences in `upstream-sync` issues;
the upgrade PR keeps the compact run-specific issue list. Update the parity
records as described in [the coverage map and the layers](#the-coverage-map-and-the-layers).
The PR can finish with outstanding parity work; the pins are not a claim of
exhaustive implementation.

Process each registered parity work package independently afterward, with its own
behavioral outcome, design and regression proof. Update or close its issue when
it is delivered.
Packages and PRs need not map one-to-one, but every PR must pass
required checks independently against candidate source. A failing upgrade check
or an incompatibility that prevents a supported integration from working cannot
be made acceptable merely by registering a follow-up.

In CI, every retained parity job is a required status check:
`parity-baseline`, `conformance-test`, and `integration-test` all block the
merge. A fixture regeneration therefore has to
land in the same pull request as the behavior change it covers.

## Spec-driven development with OpenSpec

This repository is spec-driven. Behavior lives in specs under
[`openspec/specs/`](openspec/specs), and a change to behavior starts as a
proposal rather than as a diff. The workflow is defined by
[`openspec/config.yaml`](openspec/config.yaml) (schema: `spec-driven`) and driven
by the OpenSpec CLI, which mise installs for you.

The point is that intent is reviewable separately from implementation. For a port
with a strict external contract, that matters: reviewers can disagree with what
you're building before you've built it.

### The lifecycle

A change lives in `openspec/changes/<change-name>/` and builds up a set of
artifacts:

| Artifact | Answers |
|---|---|
| `proposal.md` | What and why, including non-goals |
| `design.md` | How, including the upstream comparison and any deviation |
| `specs/<capability>/spec.md` | The delta against the current specs |
| `tasks.md` | The implementation checklist |

Once the tasks are done, the delta specs are merged into `openspec/specs/` and
the change is archived under `openspec/changes/archive/`.

### Driving it

If you use an AI coding agent, the repository ships a command for each step:

```text
/opsx-explore    think through the problem, read-only
/opsx-propose    create the change and generate its artifacts
/opsx-apply      implement the tasks
/opsx-verify     check the implementation against the artifacts
/opsx-sync       merge delta specs into the main specs
/opsx-archive    archive the completed change
```

The equivalent CLI surface, if you'd rather drive it yourself:

```bash
openspec list                                # active changes
openspec status --change "<name>"            # artifact and task status
openspec validate "<name>" --type change     # validate artifacts
```

### What CI enforces

The `OpenSpec` workflow runs on pull requests that touch `openspec/`:

- **At most one active change** per pull request.
- **Active changes must be archived before merge.** A pull request that leaves an
  unarchived change fails. Archive it and push.
- Artifacts must validate.

Pull requests that touch no OpenSpec files are not blocked — CI posts a note
suggesting the workflow. Use judgment: a typo fix, a dependency bump, or a
one-line bug fix does not need a change proposal. A new capability, a behavior
change, a new provider, or anything parity-sensitive does.

## Testing

Tests live in the same package as the code they test (white-box), use `testify`'s
`require` for preconditions and `assert` for value checks, and are table-driven
with subtests named `TestFunctionName_Scenario`. Mocks are hand-written; there is
no mocking framework. See [AGENTS.md](AGENTS.md) for the full conventions.

```bash
mise run test              # all Go tests, all modules
mise run test-short        # skip integration/E2E
mise run test-race         # short tests with the race detector, Gateway and stream-path modules
mise run test-integration  # cross-language integration tests (Go server, Vitest client)
mise run test-conformance  # replay upstream-recorded fixtures
mise run test-openai-chat-completions-adapter # official OpenAI clients against the Gateway plugin
```

Wire-format work needs a cross-language test. If you add or change a
`UIMessageChunk` type, change `PipeUIMessageStreamToResponse` or
`WriteTextStream`, add a streaming mode or response format, modify SSE headers,
or add a provider feature that produces new stream parts, add a scenario under
`test/integration/testserver/` plus a matching Vitest test. See
[`test/README.md`](test/README.md).

Bug fixes should come with a regression test. Where the bug crosses a provider or
UI wire boundary, that regression test should be a conformance fixture.

## Documentation: where things go

Documentation lives in **three** surfaces, each with one job. Keeping content in
the right place is what stops the README from re-bloating and prevents the docs
from drifting out of sync with the code.

| Surface | Owns | Examples |
|---|---|---|
| **godoc** (`doc.go` / per-symbol comments) | API reference | Function signatures, option lists, struct fields, type semantics |
| **Root `README.md`** | Landing page | Pitch, install, ONE quick start, a router into `docs/` |
| **`docs/`** | Concepts, guides, narrative | "Why it works this way", "how do I do X", per-provider setup, best practices |

### The drift boundary

When you're about to document something, ask which question you're answering:

```text
"What are the options / what's the signature?"   → godoc   (pkg.go.dev)
"Why does it work this way / how do I do X?"      → docs/
"Convince me + get me running once"               → README
```

Concretely:

- **Do not** reproduce exhaustive option tables or symbol signatures in `docs/`.
  Link to the symbol on
  [pkg.go.dev](https://pkg.go.dev/github.com/grafana/ai-sdk) instead. godoc is
  generated from the source of truth and cannot drift.
- **Keep the root README a landing page.** New feature deep-dives go in `docs/`
  (narrative) and godoc (reference), with a link from the README's
  "Documentation" router if they warrant top-level discoverability.
- **Centralize user-facing docs in `docs/`.** Don't add per-module `README.md`
  files for user-facing setup or behavior — fold that content into the relevant
  `docs/` page (e.g. a provider goes in `docs/providers/`, a middleware in
  `docs/middleware/`). `doc.go` files stay co-located as the godoc API reference.
  Contributor/tooling READMEs that are not user-facing (e.g. under `test/`) may
  stay where they are.

### docs/ structure

```text
docs/
├── README.md          index / map of the docs
├── getting-started/   installation + the two onboarding paths
├── concepts/          the mental model (architecture, messages, wire, providers)
├── guides/            task-oriented application how-tos
├── providers/         per-provider setup + writing your own
├── middleware/        overview + per-middleware integrations
└── best-practices/    production, error handling, security
```

Conventions:

- Plain GitHub-rendered markdown — no frontmatter, no site-generator syntax.
- Navigation is the `docs/README.md` index plus a per-page
  `← Prev · Up · Next →` footer.
- New pages must be linked from `docs/README.md`.
- Diagrams use mermaid (GitHub-rendered) or ASCII.
- Stub pages use a consistent template (title, intro, a visible **Status: stub**
  note, "what this will cover", "see also", nav footer) so the structure reads
  as intentional.

### Keep architecture and terminology current

When a change affects Gateway components, request ordering, authentication,
routing, protocol boundaries, streaming/failure behavior, or supported capabilities,
update the affected [architecture walkthrough and Mermaid diagrams](docs/concepts/gateway-architecture.md)
in the same change. Update the [glossary](docs/concepts/gateway-glossary.md) when
terms, aliases, code names, or their meanings change. Ground both in the resulting
implementation and keep proposed capabilities clearly separate. Changes that leave
these descriptions accurate do not require cosmetic documentation edits.

Reviews should check these documents for drift and provide before/after Mermaid
comparisons and a glossary to help reviewers understand the diff. Those comparisons
are reviewer artifacts: save them outside the repository (for example, in external
Hive context or a temporary directory), and do not commit them. The maintained
architecture diagrams describe the current system, without PR-specific change
highlighting. Validate changed documentation links and Mermaid syntax/rendering
with the available tools, recording any validation limits.

### Linting the docs

```bash
mise run lint-docs
```

Two layers run:

- **Structural** (`scripts/lint-docs.py`, no dependencies) enforces the rules
  above: dead relative links, dead `#anchor` links, missing nav footers, pages
  missing from the index, and the "no reference tables in `docs/`" contract.
- **Style** (`markdownlint-cli2`, managed by mise; config in
  `.markdownlint-cli2.jsonc`) covers prose/formatting.

Both run in CI (the `docs-lint` job) and as part of `mise run check`.

### Runnable examples

Complete, runnable programs live under [`examples/`](examples) as self-contained
Go modules (with `replace` directives to the local SDK and providers). Guides
link to them rather than embedding large programs.

Examples must `go build` and include deterministic credential-free behavioral
tests. New example modules are picked up automatically by `mise run
build-examples` and `mise run test-examples`, both wired into blocking CI.
Examples that call a real provider need credentials to *run*, but must always
compile and test without them.

## Submitting a pull request

Before you mark a pull request ready for review:

```bash
mise trust          # trust the project config on first checkout
mise deps           # install workspace dependencies
mise run check      # fmt + vet + lint + lint-docs + test
mise run build      # verify modules and examples compile
```

Checklist:

1. **Commits are signed.** See [Before you contribute](#before-you-contribute).
2. **Title is a Conventional Commit** (`feat:`, `fix:`, `docs:`, `refactor:`,
   `test:`, `chore:`, `ci:`, `build:`, `perf:`, `style:`). Pull requests are
   squash-merged with the title as the subject, so it becomes the released
   changelog entry. Write it for a reader with no other context. See
   [Releases and independent modules](#releases-and-independent-modules).
3. **Description** explains what changed, why, and how you validated it. For
   parity-sensitive work, name the upstream package and version you compared
   against.
4. **Tests** are added or updated — a regression test for a bug fix, a
   conformance fixture where the behavior crosses a wire boundary.
5. **Parity artifacts** affected by the change are updated: baseline metadata,
   fixtures and expectations as needed; `knownGaps` for accepted deviations;
   `PARITY.md` only when a surface or its status changes.
6. **OpenSpec change is archived** if the pull request touches `openspec/`.
7. **Docs** are updated for any user-visible change, in the right surface.
8. **Release intent** is carried by the title's type, and is verifiably correct
   for the modules the pull request touches.
9. **Branch is synced** with `main`.

Reviewers are assigned automatically from
[`.github/CODEOWNERS`](.github/CODEOWNERS). Community pull requests need a
maintainer to trigger CI.

## Releases and independent modules

Core, providers, middleware and Gateway are independently
versioned Go modules. Versions, changelogs, tags and GitHub Releases are produced by
[release-please](https://github.com/googleapis/release-please) from the
Conventional Commits that land on `main`. Pull requests are squash-merged with
their title as the subject, so a pull request records its release intent by
using the right type in its title:

- `fix:`, `perf:` and `refactor:` produce a patch release.
- `feat:` produces a minor release.
- `feat!:` or a `BREAKING CHANGE:` footer produces a major release.
- `chore:`, `ci:`, `docs:`, `test:`, and `build:` produce no release.

A module change is attributed to its module by the files it touches. Gateway
plugin delivery is independent of Go module releases. While modules are in the `alpha`
channel, each release advances the prerelease counter
(`v0.1.0-alpha.1` to `v0.1.0-alpha.2`).

Validate the configuration after adding a module or changing tag settings:

```bash
mise run release-check      # configuration and readiness policy tests
mise run release-preview    # dry-run of the next release pull request
```

Release automation requires `RELEASE_MODE=all` and the protections in the
[activation runbook](release/tooling/ACTIVATION.md). Ready modules, including
Gateway, release from one shared release PR. See the [release runbook](release/README.md).

## Dependency management

The repository uses Go modules across several module roots, plus a repository-root
pnpm workspace for TypeScript-side harnesses. The workspace includes the Gateway
contract tests under `ai-gateway/`; it does not change their AGPL license or the
SDK's Go module dependency graph.

### What to validate

- **Source PRs:** CI builds and tests the SDK, providers, middleware, Grafana
  client, and Gateway from the proposed source. It also verifies first-party
  requirements and dependency and license boundaries. See
  [CI](.github/workflows/ci.yml) for the seven required source checks. The `ci`
  check requires the parallel `build-test`, `lint`, `plugin-build` and
  `gateway-test` jobs to succeed, so a Gateway plugin or Gateway source test
  failure blocks merging without a separate required check. CI no longer builds
  or publishes Gateway container images. The App Platform migration and its
  plugin validation are tracked separately in #428.
- **Merge queue:** A merge queue validates each entry on a temporary
  `gh-readonly-queue/main/...` branch that combines the current tip of `main` with
  the entries ahead of it. Every workflow that reports a required check therefore
  also triggers on `merge_group`: a required check that never reports there stalls
  the entry until the queue's check timeout. A merge group always runs the full
  source checks, because the narrative-only path applies to pull requests only.
  The title, OpenSpec and release readiness checks validate the pull request and
  only report on a merge group; the CLA assistant app reports `license/cla`.
  Release, publication and cache-saving jobs run on pushes to `main` only.
- **Go module releases:** Libraries are released from one release pull request,
  whose CI is the release evidence. Readiness additionally checks current-base
  metadata and that first-party requirements are tagged or released together, and
  each published version is verified as an external consumer through the public
  Go proxy; see the [release runbook](release/README.md). `MODULE=providers/anthropic mise run verify-module`
  downloads, verifies, builds and tests one module; `mise run verify-modules` runs
  every module.
- **Narrative-only pull requests:** The fast path keeps documentation lint and
  the Gateway overview and plugin README link checks. It accepts root narrative
  paths, the reviewed Gateway guides in the docs classifier, and content edits
  to `ai-gateway/README.md`. Changes to the packaging README at
  `ai-gateway/src/README.md`, fallback README additions/removals, and mixed or
  uncertain changes run source checks.
- **CI caches:** On canonical `main`, `build-test` saves the Go module downloads
  from its ordinary successful checks on a manifest-keyed cache miss. The
  archive can be partial; Go resolves missing modules normally. Native, race,
  plugin and lint analysis caches retain their separate weekly keys. Pull
  requests do not write these Go or lint caches or wait for producers. The
  race, module-resolution and parity-baseline jobs restore the shared pnpm
  download store before the frozen workspace install; they do not save it.
- **Gateway plugin:** Gateway builds the plugin backend in `ai-gateway/pkg`, the
  standard plugin backend root, from same-revision SDK source through the
  replacements in `ai-gateway/go.mod`. `mage -v buildPlugin` builds the Linux
  backends into the built frontend package and adds the license inventory and
  `SOURCE_REVISION`; `mise run build-ai-gateway-plugin` and the shared plugin
  workflow both use it. `SOURCE_REVISION` is the checked-out commit in GitHub
  Actions and `local-unverified` elsewhere. Plugin validation runs on pull
  requests and pushes: manifest regeneration, `mise run test-ai-gateway-frontend`,
  `mise run build-ai-gateway-plugin`, `mise run test-ai-gateway-e2e`,
  `mise run validate-ai-gateway-plugin` and the plugin test host suites. Eligible
  pushes keep the validated package, built from a clean checkout of the push
  revision, as a workflow artifact. Full Gateway Go source tests run in parallel
  with the plugin build and checks. The required `race` job runs the official
  OpenAI Go and TypeScript Chat Completions contracts once. They share a
  race-enabled candidate Gateway and host; the Go stack-catalog cases use a
  separate test-only Gateway build with the same host. Run them locally with
  `mise run test-openai-chat-completions-adapter`. The `Validate AI Gateway plugin` check waits
  for both jobs to succeed before retaining the validated package; the build
  job hands off a separate, short-lived candidate artifact. Gateway Go module tags
  do not start this plugin flow. The plugin follows the create-plugin scaffold: `ai-gateway/.config/`
  changes only through `create-plugin update`, and `ai-gateway/kinds/` holds
  the app manifest source for `pnpm generate:kinds`.
- **Gateway dev publication:** for each push to `main`, the [publish
  workflow](.github/workflows/publish-ai-gateway-dev.yml) waits until the push's
  CI run shows every required source check and plugin validation succeeded, then
  publishes the plugin to the dev plugin catalog through Grafana's shared plugin
  CI/CD workflow, which is pinned to a release tag. The version is the
  `ai-gateway/package.json` version followed by `+` and the full commit SHA, such
  as `0.1.0-alpha.1+<sha>`, with the `grafana_cloud` scope, and its
  `SOURCE_REVISION` is that commit. The shared workflow lints, tests, builds,
  validates, scans and signs the package again before publishing. Publications run
  one at a time in push order: a newer push replaces one that is still waiting, so
  not every commit is published. The publish run's summary shows the published
  version. Publication runs outside the CI workflow, so it never delays or changes
  the CI evidence that release automation reads. The publish run waits about 20
  minutes for CI. If CI passes only after a re-run past that window, re-run the
  publish run by hand, but only while its commit is still the newest on `main`.
  Publishing needs a `grafana-aigateway-app` plugin stub with the Grafana Labs
  signature level in the dev catalog, which exists; the shared workflow brings its
  own credentials and runners. Publication does not publish to the ops or prod
  catalogs, or create tags or releases.
- **Gateway dev rollout:** the deployment repository pins the plugin version that
  each environment's plugin backend runs. Dev is deployed in two waves, each with
  its own pin. After a successful dev publication, the publish workflow opens one
  auto-merge pull request there that pins both dev waves to exactly the version
  just published, so they move together; the pull request links back to the
  publish run. A newer publication replaces a pin pull request that has not merged
  yet. Only a commit that is still the head of `main` is pinned: a run whose
  commit was superseded, including a rerun of an older run, skips the pin with a
  notice, so it never moves dev back. Once the pin merges and is applied, the dev
  plugin backend restarts on that version, so dev runs a commit only after its pin
  pull request merged. Ops and prod pins are not changed. The pin needs a one-time
  grant in the deployment repository that lets this workflow open those pull
  requests, and an existing pin for each dev wave to update; without the grant the
  pin job fails, and a wave without a pin is left unchanged. To roll dev back, pin
  both dev waves to an earlier published `<version>+<sha>` in the deployment
  repository. The next `main` publication replaces those pins, so also revert the
  faulty commit on `main` to keep dev on a good version.
- **Gateway staging promotion:** to promote a commit that dev already runs,
  dispatch the [promotion workflow](.github/workflows/publish-ai-gateway-ops.yml)
  from `main` with its full SHA. The workflow requires the commit's CI run and
  dev publication to have succeeded, publishes the same `<version>+<sha>` to the
  staging catalog (`ops` in the shared workflow) and requests a staging version
  pin that never merges automatically and needs review. Promotion needs a
  one-time grant and an existing staging pin in the deployment repository;
  without the grant the pin request fails after publishing. To roll staging
  back, promote an earlier commit.
- **Gateway production catalog promotion:** start with a fresh `main` commit
  published to dev, then run the ops promotion after its workflow starts
  recording the promoted SHA in its run name. Dispatch the [production publish
  workflow](.github/workflows/publish-ai-gateway-prod.yml) from `main` with that
  same full SHA. The gate requires successful source CI, a successful ops
  promotion for that SHA, and a commit that includes the production workflow
  and its source-stamping support. An older ops run without the SHA in its run
  name does not count. The shared workflow rebuilds and signs the package, publishes
  the same `<version>+<sha>` to production, and tolerates duplicates in dev and
  ops. The shared workflow also uploads versioned and latest release artifacts.
  A production catalog stub for `grafana-aigateway-app` with the Grafana Labs
  signature level is a prerequisite. Publication does not change any pins
  or start a deployment. Find the exact version in the production publish
  summary and use it to request a separate rollout with the production-only
  `grafana-aigateway-app-prod` template, after verifying that version in ops.
  The rollout needs configured production waves and trigger permission. Verify
  each wave's served version and authenticated requests before merging the next
  wave's pin.

Every `go.mod` replaces each first-party module in its
build graph with that module's directory, so builds in this repository always use
same-revision source, while consumers ignore the replacements and resolve published
tags. First-party requirements equal the module's version in
`.release-please-manifest.json` (or its `initial-version` before its first
release); pseudo-versions are not used. Release pull requests update these
requirements. Gateway may depend on SDK modules, but SDK modules must not import,
require, or replace Gateway. `scripts/module-policy.sh` implements the module
checks. These checks do not replace license review for copied code or third-party
dependencies.

```bash
mise run tidy        # sync first-party replacements and requirements, then tidy every module
```

Commit `go.mod` and `go.sum` changes together.

The pnpm test workspace is supply-chain hardened: `blockExoticSubdeps`,
`strictDepBuilds`, and a `minimumReleaseAge` gate in
`pnpm-workspace.yaml`. Do not bypass those settings to land a version bump.
Third-party dependency updates are otherwise automated via Renovate
([`renovate.json`](renovate.json)); first-party modules are excluded. Major
updates of `typescript`, `eslint`, `@typescript-eslint/*`, `typescript-eslint`
and `@stylistic/eslint-plugin` in `ai-gateway/package.json` arrive as one pull
request that is not automerged, because the Gateway frontend lint toolchain
must move together and needs human review.

### Add notices to a custom Gateway distribution

After building the plugin, run the Gateway notice packager from the module or
workspace used for the backend build, with the same `GOWORK` setting:

```bash
bash "$UPSTREAM/ai-gateway/scripts/package-licenses.sh" \
  --dist "$DIST" --frontend-root "$FRONTEND_WORKSPACE" \
  --upstream-revision "$UPSTREAM_SHA"
```

`$UPSTREAM` is the Gateway source checkout; use its full Git SHA for
`$UPSTREAM_SHA`. `$DIST` contains `plugin.json`, the webpack bundles and their
JavaScript source maps, and the Linux amd64 and arm64 binaries named after
`plugin.json`'s `executable` field. `$FRONTEND_WORKSPACE` is the repository root
used to build the frontend (with `ai-gateway/src` and its pnpm install intact).
It may be a separate copy of the same source.

The helper replaces `dist/licenses` with Gateway and SDK notices, per-binary Go
inventories, and notices for bundled frontend dependencies. It attributes local
upstream modules to `$UPSTREAM_SHA`, leaves out the custom command's main module,
and does not write or replace the distribution's own provenance. Add any
first-party notice and the distribution's source revision separately.

Run the synthetic distribution test with `mise run test-ai-gateway-packaging`.

## Reporting security issues

Do not report security vulnerabilities in public issues. Follow the
[security policy](https://github.com/grafana/ai-sdk/security/policy) for
coordinated disclosure.

## License

Contributions outside [`ai-gateway/`](ai-gateway/) are licensed under
[Apache-2.0](LICENSE). Contributions under `ai-gateway/` are licensed under
[AGPL-3.0-only](ai-gateway/LICENSE).
