# Spec Delta

## MODIFIED Requirements

### Requirement: Generated manifest consistency
The generated manifest data and code SHALL be committed and regenerated from the manifest source with a pinned generator version matching the App SDK runtime. A downloaded generator release SHALL be checksum-verified before execution. Validation SHALL fail when the generator and runtime versions differ or regeneration changes committed output.

#### Scenario: Stale generated manifest
- **WHEN** the manifest source changes without regenerated outputs
- **THEN** validation SHALL fail before packaging

#### Scenario: Generator and runtime disagree
- **WHEN** the selected generator does not match the resolved App SDK runtime version
- **THEN** validation SHALL fail before packaging even if the committed output would not change

#### Scenario: Matching generator leaves current output unchanged
- **WHEN** the pinned generator is run against the committed manifest source and the generated output is current
- **THEN** regenerating the output SHALL leave the committed files unchanged
