## Flow

The opt-in Chat profile shares the recorder proxy and rollback transaction.
It sends one bounded streaming text request from case config using the pinned
official Node SDK. The proxy validates the admitted request and complete
provider stream, then publishes native input, the actual redacted native
request, the observed SDK result and provenance together.

The existing generator uses the same SDK binding against native replay
directly. It compares with the acquisition and derives a reproducible
expectation without touching the source. Mounted Go and Node runs then
compare their SDK observations and captured native requests separately.
Case discovery depends on directories, not on whether expectation files exist.
