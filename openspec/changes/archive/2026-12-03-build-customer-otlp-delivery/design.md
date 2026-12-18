## Design

Use the deployment credential file for the two OTLP signals only. Publish per-signal references with a random startup version independent of the credential. The process holds its startup value until restart. The settings reader continues to use the App Platform service exchange credentials for reads.

The settings adapter resolves exact signal URLs from approved Cloud OTLP origins. A dedicated verifying HTTP transport sets Basic authentication at the gated send boundary, with no proxy or redirects. The exporters use explicit batch, retry and time limits and return safe failure classifications. Trace processing projects spans before batch admission. Metric views allow only reviewed instruments, label keys and closed values and disable exemplars.

## Upstream alignment

This is Grafana Cloud host composition. The registered Vercel AI SDK baseline (ai 7.0.184, provider 4.0.39 and gateway 4.0.157) has no corresponding customer settings or credential-mount integration. The change leaves model provider and frontend wire contracts intact.
