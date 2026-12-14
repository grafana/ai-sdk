## ADDED Requirements

### Requirement: Keep-alives are not generated output

StreamText SHALL forward typed pings to FullStream and OnChunk without waiting for tool buffers to flush. Pings SHALL NOT satisfy the first-output deadline, extend chunk deadlines, or add to generated content. They SHALL have no UI chunk representation.

#### Scenario: Provider pings while waiting for output

- **WHEN** a provider sends repeated pings before first output or between output chunks
- **THEN** the pings SHALL reach the full stream and its callbacks in provider order
- **AND** the corresponding first-output or chunk deadline SHALL still expire if no model output arrives in time

#### Scenario: Only typed pings before EOF

- **WHEN** the provider emits a typed ping before any part that opens the step, then closes without a finish
- **THEN** the ping SHALL open the step normally but SHALL NOT prevent the no-output error
- **AND** the UI stream SHALL include the normal lifecycle and error chunks, but no ping chunk

#### Scenario: Typed ping between text chunks

- **WHEN** a text stream with typed pings is converted to UI chunks
- **THEN** the default UI stream SHALL emit the same chunks as it would without the pings
