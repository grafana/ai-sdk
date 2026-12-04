## Editor

The generated target field is optional across providers. Vertex requires it in every primary and fallback; other providers omit it. On adding a new Vertex model or changing a target's account to Vertex, the UI can preselect its one supported publisher and writes the choice explicitly. Changing away from Vertex removes the publisher. Read-only views and fallback labels identify the publisher. The shared versioned catalog API is unchanged, along with the account's write-only credential lifecycle.

The field accepts a bare Claude model ID and documents its publisher separately. The blocklist picker takes a bare Anthropic ID and stores `anthropic/<model>`. It does not invent a resolver or change account settings. Suggestions remain offline and optional. Health reads only the first Anthropic publisher page on explicit request, without checking targets or inferring entitlement.

## Qualified discovery

For each known Anthropic mapping for the saved location, compose `<instance>/anthropic/<model>` before checking shadows, secret matches, and the shared publisher-aware blocklist. Do not spend a slot or exchange a token when none remain. After observation or a same-revision cache hit, reapply selection and project the public selector with a candidate whose provider is `vertex`, publisher is `anthropic`, and provider model ID is bare. The cache contains safe IDs scoped by catalog and revision. Publisher listings are evidence of observed hints, not availability for the project. No new providers, Google calls on save, or changes to the native adapter.

## Client evidence

The pinned Gateway 4.0.157 at `71aa4dd03a840c9a98bc7426402a96fb9fe147c2` reads `GET /config` and calls discovered public IDs. The Grafana discovery companion and Go DTO retain local candidate metadata. The stock TypeScript client need not retain the Gateway extension to invoke a qualified ID. Tests use fake transports; this doesn't claim live Google access.
