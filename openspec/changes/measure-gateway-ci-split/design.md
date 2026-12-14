## Context

The direct suite already runs in parallel. Only the timing of full recorded inbound replay changes; both arms build and test the same locked checkout. Use a push-only dedicated ref for each arm so a workflow existing only on the signed experiment branch can launch without changing the default branch.

## Goals / Non-Goals

- Measure job execution, dispatch delay and aggregate completion for each isolated arm. Compare with other observed workflow endpoints separately; the experiment does not run those endpoints.
- Preserve the production harness, Vertex witness, ProviderWire package, both freshness checks, real client invocations and direct conformance. Keep both GitHub and replay isolation boundaries.
- Do not tune caches/builds, parallelize replay rows within a lane, update required checks, publish raw payloads or imply product support.

## Decisions

- Use a fresh reserved proof ref per arm, in sequential predeclared order, both at the same signed launch commit. Check out the verifier in an isolated sparse directory and move that checkout out of the workspace before checking out the fixed production source once, at the workspace root. Verify the verifier's launch SHA, the candidate SHA and the candidate's clean worktree separately. Use one common setup for the Gateway jobs, restore-only caches, identical pins and a fixed Linux x64 runner class. Report image changes as cohort mismatch, not a win.
- Validate each unmodified report and its individual files against the pinned checkout inventory before uploading a body-free row index associated with the candidate revision, launch revision, runner image, ref and attempt. The aggregate requires expected job results and independently reconciles both downloads from the current run. A separate inbound job is intentionally skipped only in the serial arm; its inbound evidence is still mandatory.

## Risks / Trade-offs

A split needs another runner slot and restores setup on it, possibly with different compile warmth. Protected production checks are unchanged. Measurement-only checkout, verification and upload steps are visible; compare both raw workflow and job timing and attribute the extra work instead of hiding it. Stop the trial on a broken arm, mismatched evidence or environment drift. Removing the proof ref/workflow stops further trials without changing shipping CI.
