# gateway-codex-compatibility Specification

## Purpose

Define what it means for a pinned Codex release to work against the Gateway Responses route, and how the Gateway documents and observes the Codex features it accepts, flattens or drops.

## Requirements

### Requirement: Supported Codex release and configuration
The documentation SHALL name the Codex release the Gateway was checked against, the `config.toml` provider block that works (`wire_api = "responses"`, a Grafana service account token through `env_key`, and a `base_url` ending in `/v1`), and the settings that are not needed. It SHALL state that the claim covers that release and the recorded backends only, and SHALL NOT claim compatibility with every Codex release or backend.

#### Scenario: Default configuration works
- **WHEN** an operator follows the documented provider block with `web_search` and `multi_agent` left at their defaults
- **THEN** the pinned Codex release SHALL complete a conversation turn through the Gateway

#### Scenario: Release is named
- **WHEN** a reader looks for the supported release
- **THEN** the documentation SHALL name the pinned Codex tag and the date it was checked

### Requirement: Model names and the apply_patch tool
The documentation SHALL explain that Codex matches the configured model name by longest prefix against its bundled catalog, that a matching name changes the request Codex sends (the freeform `apply_patch` tool, and for most bundled names the Responses Lite shape), and that the Gateway supports neither. It SHALL tell operators to use a model name that does not match the bundled catalog, or a `model_catalog_json` entry without `apply_patch`, so that Codex edits files through the shell.

#### Scenario: Unknown model name
- **WHEN** Codex is configured with a Gateway model name that matches no bundled slug
- **THEN** the request SHALL carry no `apply_patch` tool and a file edit SHALL complete through the shell tool

#### Scenario: Catalog-matching model name
- **WHEN** an operator names a Gateway model like a bundled Codex slug
- **THEN** the documentation SHALL state that the request is refused, and the Lite shape SHALL be answered with `unsupported_client_mode`

### Requirement: Codex evidence
The compatibility claim SHALL rest on a recorded run of the pinned Codex release against the plugin test host with a real provider, covering a conversation turn, a shell tool call with continuation, a sub-agent or namespaced tool call, a file edit through the shell, and reasoning replay with a thinking model. Synthetic evidence from the codec and host tests SHALL be labeled separately from the Codex run. Anything not run SHALL be listed as a limit.

#### Scenario: Recorded run
- **WHEN** the compatibility documentation is published
- **THEN** it SHALL link the commands and results of the pinned Codex run and name each scenario it did not cover

#### Scenario: Synthetic evidence is separate
- **WHEN** a result comes from a fake provider
- **THEN** the documentation SHALL NOT present it as Codex or live provider evidence
