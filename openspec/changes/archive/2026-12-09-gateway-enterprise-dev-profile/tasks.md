## 1. Local development

- [x] 1.1 Add separate OSS and licensed Enterprise startup tasks and the opt-in Compose override.
- [x] 1.2 Document the two tasks and the Enterprise license input.

## 2. Verification

- [x] 2.1 Check missing and malformed license errors.
- [x] 2.2 Confirm the default and browser-test Compose configurations are unchanged.
- [x] 2.3 Verify licensed startup and Editor key creation. Nara ran the Enterprise mise task on her host: the license was active and an Editor created a key.
- [x] 2.4 Determine whether key creation needs an in-container hostname alias. The host test succeeded without one.

The agent sandbox's Docker shim dropped inherited environment variables, so the
agent did not run a licensed Compose test. A separate run on the same pinned
image passed the license to Grafana over stdin and verified licensed issuance.
The startup log filter was checked against the pinned Grafana source and rendered
Compose config; licensed logs were not independently checked.
