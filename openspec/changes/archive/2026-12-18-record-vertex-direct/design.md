## Decisions

Pin Anthropic Vertex SDK 1.2.1 with Anthropic SDK 1.14.0 and its matching Google auth dependency (10.9.1). The official SDK creates the Vertex body and endpoint; its Google-auth JWT request is constrained to the recorder's existing loopback OAuth relay. The relay verifies and forwards the approved grant, and the native tap checks the resulting bearer before forwarding. No files or diagnostics contain the grant, key or token. The registered Vercel baseline and Gateway production code are unchanged.
