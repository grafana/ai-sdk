## 1. Routes and access

- [x] 1.1 Declare the create, list and revoke operations in the manifest with the catalog invoke check, and regenerate the manifest and types.
- [x] 1.2 Add the key-management access class and the user-only decision, and wire the key routes into the route table and telemetry.
- [x] 1.3 Test every caller type, the namespace rule, the route table against the manifest, and the manifest's declared checks.

## 2. Key issuance

- [x] 2.1 Derive the account name from the verified UID alone, with one account for each user whatever the agent, and test that no two UIDs collide.
- [x] 2.2 Find or create the account, check it, refuse one that holds another role, add the roles it lacks and never remove one, and leave a refused account untouched.
- [x] 2.3 Scope list and revoke to the caller's own accounts by exact name, and test other users, unrelated accounts and unknown IDs.
- [x] 2.4 Apply the key cap and the expiry range, and surface Grafana's expiry refusals.
- [x] 2.5 Probe for role assignment and answer unsupported without creating anything, and leave an account a request created in place when a later step fails.
- [x] 2.6 Handle concurrent creations without a lock: look an account up again when Grafana refuses its name, and apply the same checks.
- [x] 2.7 Return the token once, audit creation and revocation without it, and test that no log, metric or later response contains it.

## 3. Grafana credentials

- [x] 3.1 Add a narrow Grafana client that never follows redirects, with a fake Grafana for tests.
- [x] 3.2 Add the managed service account credential, limited to its organization, and the per-stack token exchange credential.
- [x] 3.3 Add the `grafana_api_url` setting and select the credentials by access mode, with Cloud issuance off unless configured.

## 4. Plugin declaration and contract

- [x] 4.1 Declare the `iam` permissions and the Gateway-only app access role in `plugin.json`, and test them against the manifest's invoker role and the role names and UIDs.
- [x] 4.2 Enable managed service accounts in the local and end-to-end Grafana, and test the platform's refusal, the user-only refusal and the unsupported answer in the mounted plugin.

## 5. Documentation and specifications

- [x] 5.1 Document the routes, the limits, the offboarding step and the setup per environment in the authentication guide and the Gateway README.
- [x] 5.2 Update the architecture walkthrough and the glossary.
- [x] 5.3 Specify the capability and the access decision, and validate the specifications.
