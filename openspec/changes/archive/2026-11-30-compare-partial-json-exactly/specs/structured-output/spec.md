## ADDED Requirements

### Requirement: Partial snapshot JSON equality

Within a step, two successfully parsed partial JSON snapshots SHALL be equivalent when their JSON values are equal. Object member order and insignificant whitespace SHALL NOT affect equality; array order SHALL be significant. Numbers SHALL compare by exact decimal value, without binary floating-point rounding. Equivalent decimal and exponent spellings, including signed zeros, SHALL compare equal. Publication SHALL deliver the snapshot's original bytes, not its comparison key.

#### Scenario: Distinct exact decimals collide in binary floating point

- **WHEN** the last published partial contains `9007199254740992` and the next parsed snapshot changes that value to `9007199254740993`
- **THEN** the next snapshot SHALL be delivered unchanged
- **AND** changed publication boundaries MAY regroup buffered text deltas or change their interleaving with other text IDs, but SHALL NOT change the text of any individual part

#### Scenario: Lexical changes without semantic changes

- **WHEN** a parsed snapshot only changes equivalent number spellings such as `1` to `1.0` or `10e-1`, signed zeros, object member order, or insignificant whitespace
- **THEN** it SHALL NOT be republished

#### Scenario: A number has a large exponent

- **WHEN** a successfully parsed snapshot contains a number with a large decimal exponent
- **THEN** comparison SHALL NOT expand it or perform work proportional to the exponent's numeric magnitude

#### Scenario: Intentional difference from TypeScript

- **WHEN** distinct decimals round to the same JavaScript number, or reordering non-index object members changes the serialized JavaScript value
- **THEN** the registered TypeScript SDK's serialization-based comparison can disagree with Go
- **AND** Go SHALL retain exact decimal and order-insensitive object comparison
