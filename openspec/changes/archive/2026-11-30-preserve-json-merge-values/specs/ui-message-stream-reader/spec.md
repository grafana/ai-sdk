## ADDED Requirements

### Requirement: Readers merge message metadata without rounding numbers

Both Go readers SHALL merge paired metadata objects, keeping unmentioned members and preserving numeric tokens. Arrays, scalars and JSON null SHALL replace prior values. At each traversed object merge, override members named `__proto__`, `constructor`, and `prototype` SHALL be skipped; this rule does not filter base members or traverse copied or replaced values.

#### Scenario: Opaque numeric values survive an update

- **WHEN** either reader applies an unrelated metadata update to existing metadata containing a number outside the JavaScript safe-integer range or a number with more precision than a Go float64
- **THEN** the assembled metadata SHALL retain the original number token
- **AND** the merge SHALL NOT mutate the caller's metadata inputs

#### Scenario: Arrays and null replace and protected override keys are skipped

- **WHEN** an update replaces an array or sets a member to JSON null while also overlaying members of a nested object
- **THEN** the array and null SHALL replace the corresponding prior values
- **AND** protected override keys in the traversed objects SHALL NOT add or overwrite members

#### Scenario: Top-level null is distinct from absence

- **WHEN** a Go reader with current metadata receives explicit top-level JSON null rather than an absent metadata field
- **THEN** the reader SHALL replace its metadata with JSON null, unlike the pinned TypeScript reader, which ignores top-level null
- **AND** an absent metadata field SHALL leave existing metadata unchanged

#### Scenario: A top-level non-object value replaces metadata in Go

- **WHEN** existing metadata is an object and the update is an array or scalar
- **THEN** the Go reader SHALL replace the entire metadata value rather than apply the TypeScript reader's object-overlay rules

#### Scenario: First metadata value is copied

- **WHEN** current metadata is absent and a supplied update introduces metadata
- **THEN** the reader SHALL copy that value without applying object merge rules
