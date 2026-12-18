## Decisions

Use one authorized recorder and the same bounded guard for each native request.
Record unary JSON unchanged; preserve ordered native stream data for streamed
turns. The tool profile uses declared JSON schemas, computes a deterministic
local receipt and returns the validated argument value. The SDK-observed call ID
connects each result to its call; expected and mounted continuations are derived
independently from the call the client actually received. Reordered parallel
results and receipt-dependent arguments are checked as native request evidence.

Do not use a native Responses or Messages recording as a Chat wire reference.
The mounted Chat adapter's existing provider transformations are not changed.
