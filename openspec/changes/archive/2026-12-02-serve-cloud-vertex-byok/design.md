# Design

## Context

On the reviewed base (`24f02480`), the authenticated plugin gives non-allowlisted Cloud users and service accounts request-only access. `execution.Runtime.Call` separates `gateway` controls from ordinary provider options; `service.selectBYOK` runs `byok.DecodeRequest`, `routing.Compose` and `byok.New`. Direct Anthropic and OpenAI accounts are currently the only inputs. One unbuffered fallback model owns attempts, with one logical middleware chain and request-local attempt capture. The ProviderWire handler passes the HTTP request context to the runtime and retains stream ownership through finish or close.

The verified operator implementation base is `39461654` on the explicit-key SDK revision `695f5edf`. The registered upstream commit is `71aa4dd03a840c9a98bc7426402a96fb9fe147c2` (Gateway `4.0.157`, Anthropic `4.0.111`). The pinned [Gateway option type](https://github.com/vercel/ai/blob/71aa4dd03a840c9a98bc7426402a96fb9fe147c2/packages/gateway/src/gateway-provider-options.ts) treats BYOK accounts as opaque records; the pinned [language model](https://github.com/vercel/ai/blob/71aa4dd03a840c9a98bc7426402a96fb9fe147c2/packages/gateway/src/gateway-language-model.ts) posts them in both modes and returns the local request body. [Public Vercel BYOK docs](https://vercel.com/docs/ai-gateway/authentication-and-byok/byok) supply the Vertex field names and array order. These are wire/shape references, not evidence of private-service failover. In particular Grafana does not adopt system-account fallback.

The pinned [Vertex Anthropic adapter](https://github.com/vercel/ai/blob/71aa4dd03a840c9a98bc7426402a96fb9fe147c2/packages/google-vertex/src/anthropic/google-vertex-anthropic-provider.ts) and [Google's Claude API guide](https://docs.cloud.google.com/vertex-ai/generative-ai/docs/partner-models/claude/use-claude) informed the original destination and body design. The current baseline registers `@ai-sdk/google-vertex` `5.0.149` at the same reference for an offline provider differential. That adapter is not a Gateway BYOK client. Its differential does not establish request-scoped credentials, Gateway fallback, or live Google acceptance; the authenticated Gateway tests cover BYOK behavior separately with synthetic credentials.

## Goals / Non-Goals

**Goals:** Extend the existing account selector with the smallest typed Vertex account. Preserve request isolation, mapped content and candidate-native behavior. Prove the two clients, the authenticated handler and the outbound HTTP boundary independently.

**Non-goals:** No second OAuth implementation, changes to operator identity or discovery, tenant credential persistence, new public failure protocol, or new option aliases in the Gateway.

## Decisions

### Admit typed accounts; construct only a trusted credential document

Keep the authenticated access switch, routing controls and bounds unchanged. Parse every requested and fallback selector before account validation. For Vertex only, consume the exact `anthropic` publisher segment and keep the rest as native model data; there is no implicit publisher. Direct providers still split only on the first slash. In `byok/request.go`, decode account fields for the supplied provider using the existing Go casing/null/duplicate conventions. Validate required Vertex fields and key material for all supplied accounts, including unused ones, before executing any attempt. Reuse the operator project's safe resource-segment/location checks and the SDK's local key validation. The model suffix is model data, not a URL or a configuration lookup: keep the adapter's model resolver and escaping, without adding a catalog grammar or an inventory check.

Only `project`, `location`, `clientEmail` and `privateKey` contribute to native construction. Construct the SDK input with `type: service_account`, the accepted email and key, and the fixed `https://oauth2.googleapis.com/token` URI. Do not reuse a tenant's raw JSON or infer identity from missing fields. Explicit conflicting controls such as nonempty `apiKey`, `baseURL`, the operator's `auth` control, or a token URI override in `googleCredentials` (`token_uri` or `tokenUri`) fail selection, as does an active `modelMappings`. These are known source/destination controls at their actual scopes, not a recursive denylist. Unrelated additive fields are inert, even if their spelling suggests a credential; never forward them. Other providers keep their existing account and custom-endpoint rules.

### Reuse a candidate, not an operator identity

Feed the explicit-key Vertex candidate from the verified operator slice into `byok/model.go`, under normal per-attempt translation and the shared bounded model transport, with native retries off. Use the existing Vertex checks on consumed native options/history and pass supported fields through. Do not inherit direct Anthropic BYOK's forwarding of container controls or server-side fallback as authorization for Vertex. Keep the adapter's warning/omission behavior for unsupported fallbacks/tool changes; do not reinterpret TS aliases or synthesize `vertex.labels`. Use the common protected-call-header policy plus the operator Vertex guard for `X-Goog-Api-Key` and `X-Goog-User-Project`. Identity/egress controls are not ordinary labels or application data.

Use lazy token exchange on an actual attempt, after native validation, with a bound that includes reading the token response. Model inference and exchange share the verified outbound policies (including no redirects) but a token timeout is not an SSE timeout. Only the credential-independent transport can be shared. The source and model belong to the request/attempt, whose lifetime includes the selected SSE body; no refresh survives cancellation or completion and a late token cannot send inference. The reviewed [OAuth transport](https://github.com/golang/oauth2/blob/v0.38.0/transport.go) calls `Token()` without passing the request context, so passing context merely to inference is not proof. Verify the final operator/SDK seam on the stacked base: the durable operator path can outlast one caller's wait; the BYOK path must not retain a durable source or start a duplicate refresh mechanism. If that seam cannot support request-owned exchange, pause for dependency review instead of implementing OAuth here.

### Classify at the exchange boundary, then let the existing chain decide

| Observed failure | Disposition |
| --- | --- |
| Missing or malformed shape, invalid key bytes, conflicting source or destination | Existing fixed BYOK credentials error before I/O and before any observed attempt. |
| Valid account receives a positively identified OAuth account rejection, e.g. `invalid_grant` | Failed observed attempt before dispatch. Supply a fixed safe, retry-eligible exchange error to the existing decider. Do not promote OAuth HTTP 400 to a model status or Gateway-auth error. |
| Caller cancellation/deadline, native validation or policy refusal, or a non-account exchange failure | The caller context error wins, and local refusal does not become an OAuth retry signal. Use existing typed timeout/retryability or the retry policy of a classified OAuth service response (e.g. 503). Unrelated OAuth 400 and opaque marked exchange failures do not advance; an arbitrary description is not an account rejection. Unmarked failures do not enter this classification. |
| Native inference failure | Preserve the adapter's classification and compact native summary. Actual nonretryable inference HTTP 401/403 stops; retryable failures retain the existing rules. A synthesized SSE preflight error follows the adapter's retryability, not its numeric status alone. |

Carry only safe stage/outcome information across the OAuth seam. Never attach a raw OAuth error/cause or tokenize its description for output: `execution.Summary` can use `Error()` for an unstructured error, and capture can run before public output. Keep raw OAuth responses, exchange URLs, token/assertion material and account fields out of both evidence and sinks. Do not change the configured-key summary policy for inference errors or collect request keys for output filtering.

The existing fallback loop remains the only attempt owner. The proof boundary is unary success or the first part the adapter yields, including start, raw or error parts, not first visible text. After that the candidate remains selected; adapter-owned event/cleanup paths cannot request another account. Before commitment, a retryable inference failure can follow remote work; this is not an exactly-once or no-charge guarantee. For an account-specific token rejection, prove with HTTP counts that no inference was dispatched on the first account. Verify native SDK retry disablement and outbound replay behavior in the shared operator transport; do not add an idempotency or retry layer.

### Keep observed routing identity separate from native results

Give the physical request candidate the `vertex` routing slug and requested native model suffix before it enters the fallback observer. The SDK reports `anthropic.vertex`, and `execution.projectExpected` compares observed provider/model to the composed expectations. Match the `vertex` slug and the bare native model at the candidate boundary. The expected route retains the qualified selector and the publisher is reported separately only on a matched attempt. Preserve the SDK's response model, metadata namespace, usage and warnings. Do not synthesize an observed attempt when the model was not entered or the evidence mismatches. Broaden only the closed BYOK log allowlist for the supported slug; preserve the fixed BYOK metric model class, metadata-only export and ordinary bounded attempt summaries on responses.

### Use the existing client projection

Add optional typed `Location` and `GoogleCredentials` fields to `providers/grafana.BYOKAccount`, reuse `Project`, and omit zero `apiKey` rather than emitting it on Vertex accounts. An unset nested account object must not appear on direct accounts; capture valid direct Anthropic/OpenAI JSON before and after and show no change. Keep the independent client's generic request encoding and raw option path, without provider-specific serialization or validation in the client. Both clients retain their local request metadata: document not logging it directly, and test Go logger redaction on a credential-aware copy. This is independent of server capture and caller-visible results.

## Risks / Trade-offs

- **Identity lifetime regression** → block on the verified operator base and test cancellation during a blocked token response, late completion, and continuing then abandoning an SSE stream. Run concurrent isolation with a configured operator account present; also repeat a key on a later request to detect cross-request reuse.
- **Wrong accounts or replay masked by an HTTP success** → use distinct dummy signers and token sentinels in the authenticated command harness; count each exchange and inference, assert the signed identity/audience and actual path, and cover failed, selected, exhausted, refused and post-commit cases in both clients. Keep fakes out of recorded/provider conformance inputs.
- **Shared Bedrock touchpoints** → coordinate changes to typed account dispatch, routing/transport seams and the native CONNECT harness against the final stacked heads. Do not expand this change to Bedrock.

## Migration Plan

Stack on the verified operator Vertex and explicit-key SDK implementation; recheck the registered pin and revalidate these deltas there. Release with no stored-data or operator-config migration. Older servers return the existing unsupported-selector or credentials error for Vertex BYOK; direct requests remain compatible.
