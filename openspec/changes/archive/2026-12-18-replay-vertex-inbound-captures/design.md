## Decisions

Keep all eight Vertex exchanges verbatim. Direct replay uses the recorder's pinned official Anthropic Vertex SDK (1.2.1) and compares to its recorded observation. For translated cases, the same native Messages replay supplies the expectation for the pinned OpenAI SDK. A loopback OAuth stub and per-run test certificate support the regional native path without real credentials or external calls. The registered Vercel baseline and Gateway production code are unchanged.
