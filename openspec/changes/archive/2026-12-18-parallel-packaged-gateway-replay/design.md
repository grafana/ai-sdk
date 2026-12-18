## Context

The pinned provider and Gateway packages in `test/conformance/upstream.yaml` still define the request, stream and SDK comparisons. This change only changes how the same existing fixtures run.

## Decisions

- Assign rows by selected index, preserving original identity and final report order. Each lane owns one replay listener per provider and one active row. Native OpenAI CONNECT ports and Bedrock regional hosts keep the lanes distinguishable without modifying provider requests or relying on matching their bodies for routing.
- Retain the existing isolated Docker stack and license/revision checks for the selected backend. The production package still builds both architectures.
- Overlap the two bounded package and inbound builds. Run the Vertex and harness checks after that barrier, then overlap the packaged and prebuilt inbound replays. The same job joins all results and retains both artifact lanes; each inbound replay remains serial.
