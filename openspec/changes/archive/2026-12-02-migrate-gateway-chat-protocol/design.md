## Decisions

- Keep the official SDK calls in Go and Node. The shared runner owns the candidate build, the platform test host, bounded execution, and row results.
- Use ordered synthetic loopback replies for the existing protocol scenarios. Keep native request and SDK outcome assertions independent. A cross-provider translation does not establish byte parity with a native API.
- Run both suites at one Linux candidate revision and retain each result. Use a mismatched outbound tool-result ID to verify that the continuation assertion cannot pass solely because the SDK receives the expected final text.
- Leave catalog and namespace routing, access controls, deadlines, cancellation, post-output failure, and required-check cutover to the platform migration.
