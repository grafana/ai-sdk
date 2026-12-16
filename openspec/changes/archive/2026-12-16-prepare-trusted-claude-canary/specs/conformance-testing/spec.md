## ADDED Requirements

### Requirement: Trusted live Claude canary preparation

The conformance tools SHALL offer a manual, offline-only profile preflight for one pinned stock Claude Code read/edit workflow through the public catalog Messages route against one approved native Anthropic model. A proposed profile SHALL identify the candidate revision, CLI version and binary digest, endpoint, foreground and auxiliary model assignment, maximum native attempts, wall time, and spend ceiling. The preflight SHALL NOT launch the client or access credentials or the network.

#### Scenario: Validate a proposed run without executing it

- **WHEN** an operator explicitly requests preflight with a complete profile and no recognized CI marker
- **THEN** the tooling validates the proposal and checks creation and cleanup of the isolated workspace fixture
- **AND** it reports not executed regardless of preflight success
- **AND** omitted opt-in, a recognized CI marker, malformed fields, or an unusable workspace cause preflight to fail without echoing profile contents or diagnostic payloads
- **AND** absence of a recognized CI marker does not establish host trust

#### Scenario: Bound a later authorized live invocation

- **WHEN** the release operator separately authorizes an attended live attempt on a trusted isolated runner using a clean candidate and verified CLI
- **THEN** admission requires one invocation, at most three foreground turns, no retry or fallback, one approved model for all inference, and hard caps on native attempts including auxiliary requests, elapsed time, and spend
- **AND** the client can reach only the approved Gateway route with a least-privilege Grafana bearer and no provider key or ambient session
- **AND** the Gateway alone uses its separately managed provider credential and approved upstream egress
- **AND** no default, untrusted change, or public PR job can acquire credentials or execute the canary

#### Scenario: Check read and edit causally

- **WHEN** the checker receives ordered normalized observations from a run and its disposable workspace
- **THEN** it requires a Read of the seeded file, a successful matching tool result with the previously unprompted marker in the next foreground request, an Edit of that same file, and the successful matching Edit continuation followed by a complete terminal response
- **AND** the oracle checks normal client exit, observed attempt and turn counts and elapsed time within their declared bounds, and the exact edited bytes in the original seeded file, not just matching CLI prose, fabricated history, or a replacement file

#### Scenario: Keep unavailable or unverified proof separate

- **WHEN** future authorized execution produces evidence
- **THEN** any reported pass requires trusted attempt provenance, verified candidate, CLI, route and model, complete bounded observations, separately verified spend enforcement and cleanup, and a successful workspace oracle
- **AND** missing, unexecuted, synthetic, or partial evidence cannot pass or contribute to a recorded compatibility result or required gate
- **AND** the report binds the verified candidate revision, UTC verification date, and trusted attempt identity
- **AND** its row identifies the client version and digest, workflow, host class, route, model and tested settings, the `live-canary` evidence kind, invocation, outcome, bounded counts, and a typed failure stage when applicable
- **AND** it distinguishes setup, authentication, network, quota, provider availability, model behavior, and substantiated Gateway divergence; unknown attribution stays inconclusive
- **AND** it emits only allowlisted fields, not credentials, local paths or host details, raw requests, prompts, transcripts, tool IDs or output, or free-form logs
