## ADDED Requirements

### Requirement: Required checks report on merge queue groups

Every workflow that reports a status check required by `main` SHALL trigger on merge queue groups and report the same check name. Source jobs SHALL take the source path on a merge group, and narrative-only selection SHALL NOT apply. Checks that validate pull request metadata SHALL validate it on the pull request and report success on a merge group without re-validating. Release, publication and cache-writing jobs SHALL run only for pushes to `main`.

#### Scenario: Queued pull request

- **WHEN** a pull request enters the merge queue
- **THEN** each required GitHub Actions check SHALL report a conclusion for the merge group commit, and the source jobs SHALL run their full checks

#### Scenario: Queued narrative-only pull request

- **WHEN** a pull request classified as narrative-only enters the merge queue
- **THEN** its merge group SHALL run the full source checks

#### Scenario: Merge group branch

- **WHEN** the merge queue creates or removes a temporary merge group branch
- **THEN** no release, publication or cache save SHALL run for it
