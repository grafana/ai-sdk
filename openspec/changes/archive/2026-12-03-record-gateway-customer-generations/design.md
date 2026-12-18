## Context

The Gateway composes one model for each logical request across native adapters and ProviderWire. The generation middleware observes the completed stream and owns its completion callback. Customer settings resolve once per cold stack and the controller publishes current authority to signal pools.

## Decisions

- Give marked OTLP generations their own signal binding and use the approved OTLP trace endpoint. Ordinary trace producers cannot create generation markers. The canonical SDK span carries the generation ID and trace correlation.
- Acquire authorized metric and generation pipelines from one effective policy. The recording owns its SDK client and holds the leases through observation. Independent export queues and send-time gates remain pool-owned.
- Start a customer root with a Gateway-generated request correlation ID. Use closed logical model labels on customer-configured paths and preserve the native context across the observation boundary.
- Project the completed generation to usage, normalized finish reason and timing. Restrict queued span attributes and drop event, link and status text. Model histograms use the established metric view.

## Risks and trade-offs

OTLP delivery can fail after the caller receives the model result. Bounded queues can drop records. Development acceptance needs independent queries against customer storage.
