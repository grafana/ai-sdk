# Spec Delta

## MODIFIED Requirements

### Requirement: Stop and flush release producers

A transform's stop request SHALL close source intake and cancel producers without canceling downstream emission. Current emissions SHALL finish and flush callbacks SHALL run once in registration order, with each flush output entering later transforms.

#### Scenario: Stop while the provider would produce more text

- **WHEN** a transform emits a prefix and requests stop before the next source part
- **THEN** the prefix and flushed output remain available, the provider is canceled, and no pending tool or continuation is started
- **AND** no terminal parts are synthesized; without a completed step, collected results report no output even though the streamed prefix is retained
- **AND** graceful stop also releases pending text from Go's structured-output buffer, even when incomplete JSON did not produce a partial value

#### Scenario: The stopping transform supplies terminal parts

- **WHEN** a transform stops the source during an open model step and emits matching content and step boundaries and a final finish
- **THEN** the stream and collected result reflect those boundaries and the finish without a second execution or synthetic finish
#### Scenario: A transform stops before the first model call

- **WHEN** a transform stops on the run-wide start before a model step opens
- **THEN** no model step is recorded even if the transform emits step boundaries
