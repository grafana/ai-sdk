# Tasks

## 1. Preview recipe and access request

- [x] 1.1 Generate one scoped shell launch from the trusted named catalog prefix, with model settings unchanged unless overridden. Exercise exact clipboard contents, inherited model settings, metacharacters, missing token, and setup failure using a synthetic command.
- [x] 1.2 Provide a copyable least-privilege access request, manual check, and recovery instructions. Exercise the absence of credential fields and the clipboard fallback; describe the Preview and its limits in the Messages guide.

## 2. Saved catalog guide

- [x] 2.1 Connect the Claude Code preview to the wizard's separate Launch and Check steps without enabling capture. Exercise catalog-only and explicit-override flows, and withhold Check when the launch is unavailable.
- [x] 2.2 Add mounted tests for actual clipboard readback, manual Check, changed and removed overrides, and catalog-only launch with denied or empty optional discovery. The browser tests verify the UI without making inference requests.

## Workflow follow-up

- Run the mounted tests on the exact candidate in CI. These tests do not exercise a stock CLI, provider inference, or user credential scope.
- Retain Preview until an approved named-catalog run with the exact stock-client pin demonstrates the terminal workflow and access boundaries.
