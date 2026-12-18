## MODIFIED Requirements

### Requirement: Resolution and bounded model invocation
The handler SHALL select and invoke one logical model through the execution runtime under authenticated request policy. Configured access SHALL resolve its catalog once; BYOK SHALL use request accounts without a catalog. Both SHALL retain logical identity and run selection and execution synchronously under the effective execution deadline.

#### Scenario: Selection and shared execution policy
- **WHEN** a supported request enters host selection and invocation
- **THEN** For a supported request, the runtime SHALL select execution once under authenticated request policy and invoke the resulting logical model once.
- **AND** Configured selection SHALL resolve the exact catalog ID/alias; BYOK selection SHALL use only request provider/model/credentials.
- **AND** Selection SHALL return a nonempty valid-UTF-8 logical identity and a non-nil V4 model.
- **AND** Logical identity SHALL NOT substitute for native response identity, including when a native modelId equals it.
- **AND** The shared runtime SHALL use the earlier of the incoming deadline and the Gateway budget as the one execution deadline. It SHALL cover selection/construction, logical invocation and all underlying credential attempts, and streaming consumption SHALL use the same deadline.
- **AND** Selection, invocation and attempt boundaries SHALL NOT reset or extend the execution deadline.
- **AND** When the effective execution deadline expires, the handler SHALL classify the outcome as a timeout; when the request context is canceled, it SHALL classify it as a cancellation.
- **AND** Selection and invocation SHALL run on the request goroutine with panic containment; a result returned after the request context ended SHALL be discarded.
- **AND** A selection returned after the request context ended SHALL NOT invoke a model.
- **AND** A selector or native function that ignores cancellation SHALL hold its own request until it returns; no exactly-once or guaranteed-zeroization claim SHALL be made.

#### Scenario: Supported execution
- **WHEN** configured selection returns a valid model
- **THEN** catalog resolution and logical DoGenerate SHALL each run once

#### Scenario: BYOK execution
- **WHEN** BYOK selection returns a valid credential-attempt model
- **THEN** the logical invocation SHALL run once, the catalog SHALL not run and bounded physical attempts SHALL follow the BYOK contract

#### Scenario: Invalid resolution
- **WHEN** selection fails, panics or returns invalid identity/model values
- **THEN** the handler SHALL return a safe error without invoking an invalid model

#### Scenario: Cancellation or timeout
- **WHEN** cancellation or the request deadline becomes observable during selection or any attempt
- **THEN** no later credential attempt SHALL begin and the handler SHALL return the context outcome once the work returns

#### Scenario: Request deadline is a timeout
- **WHEN** the effective execution deadline expires during a unary attempt
- **THEN** the handler SHALL return the fixed timeout error, not the cancellation error

#### Scenario: Selector consumes the execution budget
- **WHEN** selection completes only after the request deadline expired
- **THEN** unary and streaming requests SHALL receive a pre-commit timeout JSON failure with zero model invocations

#### Scenario: Model returns after the deadline
- **WHEN** `DoGenerate` returns a valid result only after the request deadline expired
- **THEN** the handler SHALL return the fixed timeout error and SHALL NOT write the result

#### Scenario: Selection leaves only a partial budget
- **WHEN** selection consumes part of the time before the request deadline and returns a credential-attempt model
- **THEN** logical invocation, every credential attempt and streaming consumption SHALL receive only the remaining time, without a fresh deadline

#### Scenario: Request without a deadline
- **WHEN** the request context carries no deadline
- **THEN** the shared runtime SHALL apply the Gateway budget, and caller cancellation SHALL still end selection and invocation
