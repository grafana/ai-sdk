## Design

Reuse the existing installed-dependency check in the Gateway conformance
job. Verify each official profile without importing provider credentials or
a caller-supplied scenario filter. The shared offline runner executes both
inventories in a single mounted lane, preserving its existing report check.
A missing or stale fixture in either dialect fails before mounted replay.
