## 1. Schema and checks

- [x] 1.1 Add the CUE target policies and regenerate the kinds and manifests with `mise run generate-ai-gateway-kinds`.
- [x] 1.2 Convert policies into `config.Primary`, preserving optional values, and reuse shared shape and blocklist checks.
- [x] 1.3 Test valid round trips and redacted create/update and stored-catalog refusals.

## 2. Selection and catalog page

- [x] 2.1 Apply the existing candidate policy builder in stack selection.
- [x] 2.2 Test allowed and refused native requests, per-attempt behavior, saved key isolation, and unlisted deny-by-default.
- [x] 2.3 Keep policy editing API-only, prevent hidden retargeting, and test policy preservation on page saves and through the real Grafana API.

## 3. Docs and verification

- [x] 3.1 Update the README catalog section and catalog guide; keep affected architecture and glossary text aligned.
- [x] 3.2 Run formatting, direct Go lint, Gateway tests and focused race tests, frontend checks, docs lint, module boundary checks, and the review-fix loop.
- [x] 3.3 Strictly validate the change and sync its requirements.
