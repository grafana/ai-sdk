# Design

## Context

The shipped Grafana plugin builds with Mage and adds notices after webpack has produced its frontend. The pinned Vercel AI SDK provides no corresponding Grafana plugin packaging entrypoint; this change does not affect protocol parity.

## Goals / Non-Goals

Reuse the notice step with built binaries and frontend assets. Do not change how any distribution is built, validated for publication, or published.

## Decisions

- Keep the no-argument invocation for Mage. Custom distributions pass the built package directory, the frontend build's workspace root, and the upstream source revision. Overall distribution provenance is owned by the caller.
- Read each binary's Go build info rather than rerunning the build's package selection. Resolve license directories in the caller's Go module or workspace. Treat same-source upstream modules as local and omit the custom command's main module.
- Read all JavaScript chunk source maps. Use their installed package paths, including pnpm virtual-store paths, to avoid resolving a different package version from a workspace root.

## Risks / Trade-offs

The caller must retain the Go build context and installed frontend workspace until notice generation finishes. The helper does not build, fetch frontend packages, or verify distribution provenance.
