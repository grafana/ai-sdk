## Context

The existing Cloud workflows are independent of source CI and versioned releases. Dev publication follows canonical main pushes and requests a dev pin. Ops promotion is manually triggered and checks the successful dev publication of the same commit before requesting a reviewed ops pin.

This is repository delivery policy, not a Vercel AI SDK behavior, protocol or package compatibility change.

## Decisions

- Hand off each Cloud target separately. Quiesce the outgoing workflow and its pending pin requests before the incoming writer starts. Verify dev before handing off ops.
- Until ops moves, its existing promotion gate still requires historical source CI and dev publication evidence for the chosen commit; disabling dev does not generate evidence for new commits.
- Remove both workflows in one cleanup after both targets are verified. Keep their configuration intact until then for a reversible handoff. Leave public source and artifact workflows and release configuration unchanged.
- Keep any environment-specific operational instructions with the distribution that owns delivery.

## Risks

Disabling a workflow does not cancel runs already queued or started, or neutralize a pending pin request. An outgoing run or pin request can overwrite the replacement's version unless both are reconciled. Retain previously published versions for deployment rollback. Deleting the workflows before the rollback window ends makes ownership rollback depend on restoring the cleanup.
