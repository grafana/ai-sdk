## ADDED Requirements

### Requirement: Vertex uses the supported Anthropic request semantics

A configured Vertex candidate SHALL use the Go adapter's canonical
`anthropic` options and metadata namespace. The Gateway SHALL preserve
native output and warnings without reinterpreting unconsumed namespaces.
Per-attempt translation SHALL use the Anthropic semantics already supported
by Messages and Chat Completions without expanding either ingress contract.

#### Scenario: A mixed route translates to Vertex on its own attempt

- **WHEN** Messages or Chat Completions options reach a Vertex attempt
- **THEN** supported Messages effort and parallel-tool settings and Chat Completions parallel-tool settings SHALL translate to the canonical Anthropic option scope without changing another candidate's options or granting direct Anthropic-only features

#### Scenario: A direct Anthropic feature is not available on Vertex

- **WHEN** the operator tries to configure `serverFallbacks` or `skills` on a Vertex candidate
- **THEN** configuration SHALL refuse that policy
- **AND** request-time options that the Vertex adapter already warns about and ignores, such as native server-side fallbacks, SHALL retain that disposition rather than enable the feature or make it a Gateway fallback command

#### Scenario: A request attempts to override the selected Google account

- **WHEN** a configured Vertex attempt receives a caller-supplied `X-Goog-Api-Key` or `X-Goog-User-Project` header, irrespective of case
- **THEN** the candidate SHALL refuse it before native I/O, without changing the header policy of other candidates
- **AND** existing protections on authorization headers and consumed account-scoped controls SHALL still apply; otherwise supported headers and options SHALL remain available
