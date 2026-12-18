# Configure the Chat token-limit field per provider

The pinned compatible provider uses `max_tokens` for the common output
budget. Some Chat endpoints require `max_completion_tokens`. Operators can
select that field per provider so clients can use either spelling across
fallback candidates. The gateway uses the provider's existing request
transform. ProviderWire callers retain their raw native options.
