## Context

This change consumes the required replay inventory from #1358's runner change. The pinned upstream AI SDK and Gateway provider versions are unchanged; CI artifact transport and scheduling are local implementation details, not upstream behavior or wire changes.

## Decisions

- The package build and test-helper build run on separate runners. Each produces an archive and SHA-256; consumers verify the digest before extraction and take the verified directory from the restore step output. Package tests depend only on the package build; replay shards consume both archives, and Vertex needs only the helper archive. The existing main plugin job keeps its standalone host suite so conformance helper failures cannot block plugin retention. Helper work has independent deadlines. Loopback certificates are generated only in test invocations.
- Direct Go replay, TypeScript harness and recorded-expectation freshness run without waiting for the build. The Vertex replay still runs and uses the packaged test helpers. Plugin frontend checks run independently; Playwright, package validation and the main-only plugin host suite retain their checks.
- The test-helper build publishes the deterministic matrix using the measured row-work target. Shards do not stop each other after a failure. The required check confirms every prerequisite and reconciles reports from the current attempt rather than trusting matrix completion alone.
- The shared Go build cache uses the workspace `go.mod` and `go.sum` digest, toolchain version, workload, and weekly bucket in its exact key. Compatible previous weeks and builds are restore-only fallbacks. Only canonical main saves, so a dependency change can seed a new key immediately instead of waiting for the next week.
- A positively classified documentation-only pull request bypasses the work. A main push, merge group, or uncertain classification takes the full source path. Release artifact names, promotion gates, and retention are unchanged. A full rerun may replace same-name outputs only after passing the existing validation and promotion gates again.
