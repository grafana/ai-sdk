## Context

This change consumes the required replay inventory from #1358's runner change. The pinned upstream AI SDK and Gateway provider versions are unchanged; CI artifact transport and scheduling are local implementation details, not upstream behavior or wire changes.

## Decisions

- The early Gateway build produces one archive with the dual-architecture plugin package and run-specific compiled test helpers. Consumers check the SHA-256 provided by the same workflow's producer before extracting. Loopback certificates are generated only inside test invocations. Helper build groups have independent deadlines and report readiness separately. If the command bundle is unavailable, the eligible main plugin job still runs the same required host suite with its standalone build, so a conformance-only setup failure cannot block plugin retention.
- Direct Go replay, TypeScript harness and recorded-expectation freshness run without waiting for the build. The Vertex replay still runs and uses the packaged test helpers. Plugin frontend checks run independently; Playwright, package validation and the main-only plugin host suite retain their checks.
- The build publishes the deterministic matrix using the measured row-work target. Shards do not stop each other after a failure. The required check confirms every prerequisite and reconciles reports from the current attempt rather than trusting matrix completion alone.
- A positively classified documentation-only pull request bypasses the work. A main push, merge group, or uncertain classification takes the full source path. Release artifact names, promotion gates, and retention are unchanged. A full rerun may replace same-name outputs only after passing the existing validation and promotion gates again.
