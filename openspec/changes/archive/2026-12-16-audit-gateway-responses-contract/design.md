## Context

This is the public contract layer of the mounted Responses coverage stack on #1246. Evidence should distinguish pinned imported data, older native stream recordings, and synthetic policy or failure controls.

## Decisions

- Reuse the in-process platform host and its two independently observable Anthropic fake destinations. Assertions cover what the caller sees and which native request, if any, occurs. Use direct Gateway-handler tests to observe body reads after access denial.
- Replay the unchanged `unary-phase` fixture from the registered Vercel OpenAI baseline over loopback HTTPS. Compare the official Go SDK's direct and mounted observations for order, status, text and usage; compare the actual native request separately. Do not claim full native field fidelity.
- Document open coverage by layer instead of multiplying rows across products, hosts, or languages. Keep recorded success and mounted terminal work separate from this layer.

## Non-goals

Live provider acquisition, Codex or packaged Grafana certification, unsupported OpenAI operations, and changing the CI matrix.
