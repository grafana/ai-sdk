## MODIFIED Requirements

### Requirement: Cancellation and timeouts
The earlier of the incoming deadline and the shared Gateway budget SHALL bound selection, setup, attempts and streaming without resets. Idle timeout SHALL follow represented provider parts; cancellation and timeout SHALL retain terminal authority, bounded cleanup and writer-failure behavior, including after a written finish.

#### Scenario: Streaming deadline and terminal policy
- **WHEN** selection or streaming encounters cancellation, timeout or competing terminal conditions
- **THEN** The execution context's deadline SHALL cover selection/construction, logical `DoStream` setup, all credential attempts and stream consumption.
- **AND** Logical invocation, credential attempts and stream establishment SHALL NOT reset or extend the request deadline.
- **AND** Expiry of the execution context's deadline SHALL be a timeout, and cancellation of the request context SHALL be a cancellation.
- **AND** Selection and setup SHALL run synchronously under the execution context; a selection or stream returned after it ended SHALL be discarded under gateway-execution-runtime.
- **AND** After stream commitment, the configured idle timeout SHALL restart after each accepted provider part is successfully represented, including a consumed start and a written provider error.
- **AND** Request cancellation, request deadline expiry, or idle timeout SHALL cancel selection/provider work before the corresponding safe terminal response or event is written.
- **AND** A valid finish written before another terminal outcome SHALL remain written and SHALL NOT be retracted; a later request cancellation, request deadline expiry or idle timeout SHALL still produce its corresponding safe terminal event after it.
- **AND** When provider output, cancellation, and timeout become ready concurrently before terminal output, any applicable safe bounded outcome MAY win; the protocol does not define scheduler-level precedence.
- **AND** Writer failure SHALL terminate immediately without another write.

#### Scenario: Terminal conditions race
- **WHEN** provider output, request cancellation, the request deadline or the idle timeout become ready concurrently before terminal output
- **THEN** the handler SHALL produce at most one applicable bounded terminal outcome and SHALL not leak or clean up the stream twice
- **AND** if the runtime observes deadline expiry before returning a ready provider part, it SHALL report the timeout without returning that part, even if it is a finish

#### Scenario: Selection exhausts streaming time
- **WHEN** selection returns only after the request deadline expired
- **THEN** the handler SHALL return a pre-commit timeout JSON failure with zero logical model invocations

#### Scenario: Attempts inherit the remaining budget
- **WHEN** selection consumes part of the time before the request deadline and the chosen model then tries multiple eligible credentials
- **THEN** every attempt and subsequent stream consumption SHALL use only the remaining time without resetting it

#### Scenario: Total timeout cancels provider before output
- **WHEN** the request deadline expires during setup or stream consumption
- **THEN** the model context SHALL be canceled before the timeout response or event is encoded or written, and that response or event SHALL use the timeout category

#### Scenario: Idle timeout cancels provider before output
- **WHEN** the idle timeout expires after stream establishment
- **THEN** the model context SHALL be canceled before the idle-timeout event is encoded or written

#### Scenario: Provider finish arrives before termination
- **WHEN** a valid finish is the last lifecycle part written before cancellation or timeout terminates the stream
- **THEN** the finish SHALL remain written and SHALL NOT be retracted or followed by a synthetic finish
- **AND** provider work SHALL be canceled before the terminal event is encoded, and the timeout error, or the cancellation error while the writer is still usable, SHALL be attempted after the finish as that terminal event

#### Scenario: Accepted activity resets idle time
- **WHEN** accepted provider parts arrive within each idle interval before the request deadline
- **THEN** the idle timeout SHALL restart after each represented part and SHALL not expire solely because total stream age exceeds one idle interval

#### Scenario: Stream without a request deadline
- **WHEN** the request context carries no deadline and the provider keeps emitting parts within the idle duration
- **THEN** the stream SHALL continue until provider close, caller cancellation, an idle timeout, or Gateway budget expiry
