## Design

Create a random UUIDv4 when constructing the customer MeterProvider. Project a resource containing the fixed service name and this UUID at export time, after the SDK has merged its environment attributes. Reuse it for periodic collection, explicit flush and shutdown.

An ID per process would still collide when a retiring provider flushes after its replacement starts. Allocating an ID per provider permits bounded draining. Rollouts and idle eviction create new series when the next provider records measurements. Measure peak active series and distinct series over 24 hours in DEV under steady, rolling and intermittent workloads.

## Upstream alignment

The registered Vercel Gateway 4.0.163 is a model client. Customer OTLP metric writers belong to the Grafana Gateway host.
