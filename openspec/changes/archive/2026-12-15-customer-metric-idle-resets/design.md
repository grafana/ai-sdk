## Decisions

Use a bounded, process-local cache of retired IDs. Only an exact match can take an ID, and checkout removes it under the same lock. Keep the discovery cache authoritative for every provider and send. Retire idle metric clients five seconds earlier to allow a final authorized collection.

Keep the SDK cumulative. Compare counts with acknowledged totals and subtract offsets only after an idle transition. Preserve an unconfirmed zero across a failed export. Send initial points separately so that an unsuccessful baseline prevents the dependent measurements from being sent first.

## Trade-offs

Long-lived cumulative totals can produce phantom traffic when a consumer treats the last sample as a window total. Resetting per idle series avoids that repeated value, at the cost of more resets and loss of lifetime extrema. Queries can still extrapolate or miss samples at window boundaries. An ambiguous failure disqualifies the ID for reuse. Process restarts allocate new IDs.
