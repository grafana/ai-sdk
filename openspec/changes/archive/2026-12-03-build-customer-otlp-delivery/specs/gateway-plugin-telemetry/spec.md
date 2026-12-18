## MODIFIED Requirements

### Requirement: Host-configured tracing
Request handling SHALL continue the trace context that the plugin host's instrumented protocol server provides, and request-scoped log records SHALL carry its trace and span identifiers. The Gateway SHALL use only host-configured exporters for operator traces. Customer trace exporters SHALL follow the separate `gateway-customer-telemetry` requirements. The Gateway SHALL NOT add span attributes containing credentials, payloads or provider topology.

#### Scenario: Traced request
- **WHEN** a traced route request reaches the Gateway with host tracing configured
- **THEN** the Gateway's request-scoped log records SHALL carry the incoming trace identifier

#### Scenario: Tracing not configured
- **WHEN** the host supplies no tracing configuration
- **THEN** the Gateway SHALL serve requests without creating an operator trace exporter
