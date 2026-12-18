# Require explicit publishers in saved Vertex catalogs

## Why

A saved Vertex connection represents a Google project, location, and service account, not a particular model publisher. Put the publisher on the route target so a connection can support more publishers without guessing which adapter to use.

## What changes

- Require `publisher: anthropic` on every listed Vertex primary and fallback. Reject publisher settings on the connection or on non-Vertex targets.
- Qualify unlisted Vertex selectors as `instance/anthropic/model` and scope Vertex blocklist values as `anthropic/model`. Reject the implicit-publisher forms rather than interpreting them.
- Show `publisher` as a separate fact on Vertex discovery candidates and physical attempt summaries. Keep the routing slug `vertex`, literal model ID, account, and native response identity distinct.

## Impact

Updates `gateway-model-catalog-kind`, `gateway-stack-catalog-runtime`, and `gateway-configured-discovery`. No credential migration, new provider, SDK change, UI, or inventory probe. Saved draft catalogs using the old form need a spec edit; a same-provider edit can retain its secure value.
