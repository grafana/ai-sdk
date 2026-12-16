## ADDED Requirements

### Requirement: Recorded Responses successful stream breadth

The mounted Responses replay SHALL compare direct and mounted successful streams with both pinned official SDKs for distinct supported families in the legacy tape set. It SHALL preserve the original inputs and existing selected text, single-tool and strict-object cases.

#### Scenario: Sibling calls and dependent turns

- **WHEN** a recording contains multiple calls in one turn or a chain of dependent calls
- **THEN** the comparison SHALL check each item's ordered lifecycle and argument fragments with their item and call identities
- **AND** each SDK-observed call SHALL receive its corresponding recorded application result in the correct continuation
- **AND** the replay SHALL check the actual request issued by each SDK, then verify each native request against its separately recorded history and backend credential role

#### Scenario: Reasoning and structured outputs

- **WHEN** a recording contains reasoning together with text or tool items, or returns a distinct declared structured format
- **THEN** the comparison SHALL check reasoning summaries, item order, text and completed usage, accounting for the codec's omission of encrypted reasoning and its omission of reasoning items from the native continuation
- **AND** structured text SHALL satisfy the recorded native format, including array and choice wrappers and schema-less JSON objects
- **AND** saved evidence SHALL redact opaque encrypted reasoning without relaxing the runtime request comparison

#### Scenario: Missing or misassociated stream evidence

- **WHEN** a comparison has a lost or reordered fragment, or a continuation binds an output to the wrong recorded call
- **THEN** the comparison SHALL fail even if a terminal answer is present.
