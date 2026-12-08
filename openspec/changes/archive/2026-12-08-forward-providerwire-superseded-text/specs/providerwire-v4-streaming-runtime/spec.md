## MODIFIED Requirements

### Requirement: Native response metadata and text block state
Streaming SHALL preserve represented native identity and sequential text-block state, validate required/optional fields before output and retain terminal/commitment authority. Route identity SHALL not fabricate native fields or alter independent configured/BYOK observation.

#### Scenario: Native response metadata and text block state policy
- **WHEN** the activated Gateway enforces this contract
- **THEN** After public start, the state machine SHALL accept response-metadata and finish parts under the sequential response segment rules, sequential or superseded text blocks, independent tool events under gateway-streaming-function-tools, supported reasoning/sources/custom under their capabilities and non-terminal provider errors. Response metadata SHALL copy representable native ResponseID, ModelID and Timestamp at registered id, modelId and timestamp fields. Nonempty native strings SHALL remain unchanged; optional empty Go strings and zero timestamps SHALL be omitted as documented unrepresentable-presence adaptations. A nonzero timestamp SHALL encode a validated UTC RFC3339Nano instant. A provider metadata part with no identity SHALL contain only its type. The runtime SHALL NOT synthesize missing metadata or substitute requested/canonical route identity. Provider identity, headers and opaque metadata remain outside this scoped identity change.
- **AND** Configured canonical identity SHALL remain authoritative for configured resolution and operator logical metrics, separately from returned identity. BYOK selection and observation SHALL instead follow the request-scoped identity and bounded-cardinality rules in gateway-text-observability, without catalog lookup or response-derived logical identity. Each text-start ID SHALL remain nonempty, valid UTF-8 and unique within its response segment, opening the active text block, retiring an open one. Deltas/ends SHALL use its active ID and required empty deltas SHALL survive. Provider errors SHALL not change text/segment state. Reasoning, source, custom and tool output SHALL NOT prevent a later response-metadata part once no block is open. New native identity strings and timestamps SHALL be validated before any write.

#### Scenario: Native metadata precedes output
- **WHEN** a configured provider emits native response identity different from requested alias and canonical route before payload output
- **THEN** the event SHALL preserve the native values without changing route resolution or canonical operator metrics

#### Scenario: BYOK native identity differs from request identity
- **WHEN** a BYOK provider emits native response identity different from the requested provider/model
- **THEN** the event SHALL preserve representable native values while logical observation retains its request-scoped identity and fixed model metric class
- **AND** neither identity SHALL trigger catalog lookup

#### Scenario: Metadata has partial or no native identity
- **WHEN** the provider emits partial identity or an identity-free metadata part
- **THEN** only supplied representable fields SHALL appear, with no canonical fallback
- **AND** no metadata part SHALL be manufactured for a provider that emitted none

#### Scenario: Native model ID is not a public route
- **WHEN** modelId contains valid native Unicode, spaces or punctuation outside public route syntax
- **THEN** the native modelId SHALL remain unchanged

Each text-start, text-delta and text-end SHALL preserve supported opaque providerMetadata at its original event position under gateway-provider-metadata, including absent versus explicit empty presence. Content metadata SHALL NOT be moved into response-metadata.

#### Scenario: Sequential text blocks are valid
- **WHEN** a provider emits multiple non-overlapping text start/delta/end blocks with IDs unique within their segment
- **THEN** all events SHALL be emitted in order and empty delta strings SHALL remain present

#### Scenario: Text lifecycle is invalid
- **WHEN** a text ID is empty, invalid UTF-8, reused within its segment, mismatched with the active block (including a retired block's ID), or ended without an active matching block
- **THEN** the handler SHALL cancel provider work and attempt at most one synthetic terminal internal error

#### Scenario: Superseded text is forwarded
- **WHEN** a provider emits a text start with an unused ID while another text block is open, whatever the provider, and then deltas and an end for the new block before a valid finish
- **THEN** every part SHALL be written in provider order, including both starts and without a synthesized end for the earlier block, and the response SHALL end at clean EOF
- **AND** the retired ID SHALL remain reserved for its segment and SHALL be free again in a later segment

#### Scenario: Superseded text stays strict
- **WHEN** a retired block receives a delta or end, a retired or ended ID is reused within its segment, a superseding start has an empty ID, or a finish, response metadata, reasoning, tool-input or preview rule is broken after a retirement
- **THEN** the part SHALL NOT be written, even where a direct provider stream would carry it, provider work SHALL be canceled and at most one synthetic terminal internal error SHALL be attempted

#### Scenario: Metadata placement is invalid
- **WHEN** metadata arrives while a text, reasoning or tool-input block is open or a tool preview series lacks its final result
- **THEN** it SHALL not be forwarded and the existing safe terminal behavior SHALL apply

#### Scenario: Metadata follows closed output
- **WHEN** metadata arrives after text, tool, reasoning, source or custom output with no block open
- **THEN** it SHALL be forwarded and open a new response segment

#### Scenario: Metadata representation exceeds bounds
- **WHEN** native identity contains invalid UTF-8 or an invalid timestamp
- **THEN** no metadata bytes SHALL be written and at most one safe terminal error SHALL be attempted
- **WHEN** valid native identity strings encode to a frame above the former 1 MiB limit
- **THEN** the complete metadata event SHALL be written

#### Scenario: Text metadata changes at end
- **WHEN** text-start supplies an object, text-delta omits metadata and text-end supplies an empty or replacement object
- **THEN** those exact metadata positions and presence states SHALL reach both clients in order, with no deep merge or relocation

### Requirement: Canonical telemetry and sequential text lifecycle

Canonical identity SHALL remain authoritative for resolution and operator logical metrics, separately from returned identity. Each text-start ID SHALL remain nonempty, valid UTF-8 and unique within its response segment, opening the active text block, retiring an open one. Deltas/ends SHALL use its active ID and required empty deltas SHALL survive. Provider errors SHALL not change text/segment state. Reasoning, source, custom and tool output SHALL follow the sequential response segment rules.

#### Scenario: Canonical telemetry and sequential text lifecycle
- **WHEN** a provider error interleaves with a text block whose ID differs from native model identity
- **THEN** canonical telemetry SHALL stay separate, the active nonempty UTF-8 text ID SHALL remain unique within its segment, and errors SHALL NOT change text/segment state
