# Spec Delta

## ADDED Requirements

### Requirement: The ci check covers Gateway plugin and source tests

The required `ci` check SHALL succeed only when the build and test, lint, Gateway plugin build and test, and full Gateway source test jobs all succeed. A failed, skipped or cancelled one of those jobs SHALL fail `ci`. The `ci` check SHALL NOT depend on the plugin-validation job that promotes the validated artifact.

#### Scenario: Gateway plugin or source test fails

- **WHEN** the Gateway plugin build and test job or the full Gateway source test job fails or is cancelled
- **THEN** `ci` SHALL fail, so the failure blocks merging through the required `ci` check

#### Scenario: Narrative-only pull request

- **WHEN** a narrative-only pull request skips the source work of those jobs and each reports success
- **THEN** `ci` SHALL report success
