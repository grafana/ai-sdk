## ADDED Requirements

### Requirement: Partial snapshot JSON equality

Within a step, partial snapshots SHALL deduplicate as parsed JSON with number spellings preserved. Object member order and insignificant whitespace SHALL NOT affect equality; array order SHALL matter. Publication SHALL deliver the original snapshot bytes. For JSON object snapshots, the pinned TypeScript SDK instead compares serialized JavaScript values, which can distinguish reordered members.

#### Scenario: Number spellings change

- **WHEN** a number changes from `9007199254740992` to `9007199254740993`, or from `1` to `1.0`
- **THEN** Go SHALL publish the new snapshot; the pinned TypeScript SDK may suppress it after parsing JavaScript numbers
- **AND** Go MAY flush the associated text delta earlier without changing the assembled text of any part
