## MODIFIED Requirements

### Requirement: Check the saved catalog from its page
The saved page SHALL offer **Check health** only for a connected catalog when the caller has catalog read and `modelcatalogs/health` `get` access. It SHALL prevent duplicate submissions and report route failures apart from probe results. The sole automatic check SHALL be once after successful creation of a catalog with no Bedrock providers, and only with both permissions.

#### Scenario: Writer checks a catalog
- **WHEN** a caller with both permissions clicks **Check health** on a saved catalog with at least one provider
- **THEN** the page SHALL request one health check for that catalog and display its progress without modifying the catalog

#### Scenario: Caller may read or invoke but may not run health
- **WHEN** a caller without health permission opens a stored catalog
- **THEN** the page SHALL neither show the control nor request health results

#### Scenario: A saved catalog has no providers
- **WHEN** a writer tries to create a catalog without a provider
- **THEN** the catalog SHALL NOT be saved and the page SHALL NOT check health

#### Scenario: A writer arrives after creating a catalog
- **WHEN** a writer with health permission arrives from a successful catalog create with no Bedrock provider
- **THEN** the page SHALL run one check using the saved catalog and show the usual result
- **AND** refreshing or returning to that page SHALL NOT start another check

#### Scenario: Writer creates or edits a Bedrock catalog
- **WHEN** the writer saves a new Bedrock catalog, connects or rotates a Bedrock account, or edits a saved Bedrock catalog
- **THEN** the action SHALL NOT issue a health or provider inventory request automatically

### Requirement: New providers connected in the app serve unlisted models
The shared provider form SHALL disclose that a new non-Bedrock provider serves every model and save that provider with `serveAllModels: true`. A new Bedrock provider SHALL start in listed-only mode and SHALL disclose that unlisted selection requires opt-in on the saved provider. This applies on catalog creation and when connecting another provider. The form SHALL NOT change other providers or the API default for an omitted field.

#### Scenario: Create with one provider and no listed models
- **WHEN** a writer creates a catalog with a non-Bedrock provider in the app
- **THEN** the app SHALL save its first provider enabled for unlisted serving, with no listed models required

#### Scenario: Connect a provider on a saved catalog
- **WHEN** a writer connects another non-Bedrock provider in the app
- **THEN** the update SHALL enable unlisted serving for that provider alone and preserve existing providers and listed models

#### Scenario: Create or connect with Bedrock
- **WHEN** a writer saves a new Bedrock provider from the app
- **THEN** the new provider SHALL serve listed targets only, even if another instance serves unlisted models

## ADDED Requirements

### Requirement: Connect and rotate a saved Bedrock provider
An authorized catalog writer SHALL enter the provider name, required source region, access key ID, secret access key and optional session token when connecting Bedrock. Credential inputs SHALL be masked, write-only and transient. Rotation SHALL replace the complete credential in one owned secure slot. The form SHALL NOT offer a custom endpoint or alternative authentication.

#### Scenario: Connect or rotate with a session
- **WHEN** a writer saves a new Bedrock provider or confirms rotation with a session token
- **THEN** the app SHALL send one inline secure value with the complete saved SigV4 bundle and SHALL NOT put any credential in spec, navigation state, read projections or diagnostics

#### Scenario: Ordinary edit or session removed by rotation
- **WHEN** a writer edits a model or serving settings, or replaces an account's credential with a complete pair and no session token
- **THEN** ordinary edits SHALL omit secure writes and rotation without a token SHALL store a complete bundle with no old token

#### Scenario: Close or reload
- **WHEN** the writer closes, reloads or returns after a save
- **THEN** stored credential fields SHALL NOT be fetched or displayed or retained in general editor state, browser storage, error feedback or telemetry

### Requirement: Explain Bedrock listing evidence and allow manual targets
Bedrock picker and health feedback SHALL distinguish complete results, partial results, empty successful inventory, failure and unobserved targets, without representing any of them as proof of inference. Manual exact target entry SHALL stay usable independently of listing.

#### Scenario: Denied, busy, delayed or partial inventory
- **WHEN** a writer browses a saved Bedrock provider and the list fails, reaches a bound or is pending
- **THEN** any safe partial IDs SHALL be selectable, failure and incomplete states SHALL be distinct, and typed IDs or ARNs SHALL not be replaced, disabled or gated by inventory

#### Scenario: Bedrock health reports partial evidence
- **WHEN** health observed a target but did not finish the Bedrock listing
- **THEN** the provider SHALL show incomplete listing, observed positions SHALL say listed, and unobserved positions SHALL say not checked rather than unavailable

#### Scenario: Response belongs to old saved state
- **WHEN** an in-flight Bedrock result arrives after edit, rotation, provider change, permission loss or navigation supersedes its view
- **THEN** the app SHALL NOT display or reuse the obsolete result

#### Scenario: Opt in or manage blocklist
- **WHEN** the writer edits serving settings for a Bedrock provider
- **THEN** the page SHALL explain the qualified selector and case-sensitive Bedrock ID/ARN leaf matching, and save each change without rewriting the credential or other providers
