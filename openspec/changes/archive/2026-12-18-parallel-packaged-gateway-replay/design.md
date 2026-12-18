## Context

The pinned provider and Gateway packages in `test/conformance/upstream.yaml` still define the request, stream and SDK comparisons. This change only changes how the same existing fixtures run.

## Decisions

- Assign rows by selected index, preserving original identity and final report order. Each lane owns one replay listener per provider and one active row. Native OpenAI CONNECT ports and Bedrock regional hosts keep the lanes distinguishable without modifying provider requests or relying on matching their bodies for routing.
- Retain the existing isolated Docker stack and license/revision checks for the selected backend. The production package still builds both architectures.
- Launch the independent harness, Vertex, packaged and recorded inbound phases after dependency installation; join all results in the same job and retain both artifact lanes. Inbound execution itself remains serial.
