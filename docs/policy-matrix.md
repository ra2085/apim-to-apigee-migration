# Policy Coverage and Migration Waves

`apim2apigee` generates ready-to-deploy Apigee proxy bundles and shared flows directly from your APIM export. See [Technical Details](reference/technical-details.md#bundle-format-and-yaml-options) for exact bundle file format details and YAML conversion options.

## Two-Wave Migration Approach

Splitting migration into two waves lowers cutover risk and avoids forcing client updates at the same time you change gateways.

- **Wave 1 (Lift and Harden, default):** Keep API contracts and wire behavior compatible with APIM while applying safe Apigee defaults (masked secret variables, enforced backend TLS verification, strict JWT validation, aligned timeouts, and Cloud Armor for IP allowlists). Three security checks are mandatory in Wave 1: reject wildcard CORS (`*`) combined with credentials unless waived, gate payload-inspection policies on allowed `Content-Type` headers, and protect authorization fields against duplicate JSON keys.
- **Wave 2 (Modernize, after cutover):** Rename headers (such as `Ocp-Apim-Subscription-Key` to `x-api-key`), remove query-parameter keys, standardize error responses (such as RFC 9457), align quota status codes (`403` to `429`), turn on strict OpenAPI validation, and move header/query versioning to path versioning.

## Standard vs. Extensible Metering

Under Pay-as-you-go and Subscription 2024, **Extensible** proxy calls meter at up to **5x** the cost of **Standard** calls ($100/$80/$64 vs. $20/$16/$13 per 1M calls on PAYG tiers; confirm current pricing).

- Standard proxies can only use the 18 Standard policies listed in [Technical Details](reference/technical-details.md#standard-apigee-x-policies) and cannot belong to API Products.
- Common policies such as `VerifyAPIKey`, `OAuthV2`, `AssignMessage`, `Quota`, `KeyValueMapOperations`, `FlowCallout`, `MessageLogging`, `ExtractVariables`, `ResponseCache`, `ServiceCallout`, `Javascript`, `JavaCallout`, `EventFlow`, `PromptTokenLimit`, and `LLMTokenQuota` are **Extensible**.
- Attaching **any** Flow Hook upgrades every proxy in that environment to Extensible. Keep anonymous or JWT-only Standard proxies in a separate environment without Flow Hooks.

## Policy Coverage Matrix

### Direct Translation

These policies map cleanly to built-in Apigee X or Cloud Load Balancing capabilities:

| Azure APIM Policy | Apigee X Target | Key Note |
| :--- | :--- | :--- |
| `set-header`, `set-query-parameter`, `set-method`, `set-status` | `AssignMessage` (or `HTTPModifier` for Standard) | Escape literal `{` and `}` characters. |
| `cors` | `CORS` | Blocks `*` with credentials enabled by default. |
| `ip-filter` | **Google Cloud Armor** | Emits a `TODO`; enforce IP allowlists at Cloud Armor behind Cloud LB. |
| `check-header` | Condition / `AssertCondition` + `RaiseFault` | Guard against duplicate headers. |
| `validate-jwt` (static) | `VerifyJWT` | Uses fixed algorithm and static JWKS URI; fails closed. |
| `authentication-basic` | `BasicAuthentication` | Reads credentials from masked KVM (`private.*`). |
| `authentication-certificate` | `TargetServer` / `SSLInfo` | Uses `ref://` Keystore and Truststore references. |
| `rewrite-uri` (simple) | `AssignMessage` (`target.url`) | Disables path-suffix copying only when rewriting. |
| `return-response` / `mock-response` | `RaiseFault` / loopback `AssignMessage` | Skips `OPTIONS` preflight requests. |
| `set-backend-service` (static) | `HTTPTargetConnection` / `TargetServer` | Enforces TLS with an explicit `TrustStore`. |
| `cache-lookup` / `cache-store` / `cache-remove-value` | `ResponseCache` / `InvalidateCache` | Place after auth; 256 KB L2 entry cap; skip errors. |
| `xml-to-json` / `json-to-xml` / `xsl-transform` | `XMLToJSON` / `JSONToXML` / `XSLTransform` | Check single-element array and attribute-prefix parity. |
| `rate-limit*` / `quota*` (calls-only) | `Quota` (distributed, async) | APIM `quota*` returns `403`; Apigee returns `429`. |

### Assisted Translation (`apim-translate` Skill)

These policies have semantic differences between APIM and Apigee X. The CLI scaffolds placeholders and the included `apim-translate` skill translates them with review:

- Branching and routing: `choose`/`when`, dynamic or pool `set-backend-service`, `retry` (`LoadBalancer` with at least two `TargetServer`s), `include-fragment`, `forward-request`.
- Callouts and logging: `send-request` (`ServiceCallout`), simple `send-one-way-request`, `trace` (`TraceCapture`), `emit-metric` (`DataCapture`), `log-to-eventhub` (`PublishMessage`).
- Auth and validation: `authentication-managed-identity`, `validate-azure-ad-token` (`VerifyJWT`), `validate-client-certificate` (Cloud LB mTLS), `validate-*` payload checks, `validate-graphql-request`.
- Transforms and limits: Liquid `set-body`, simple C# `set-variable`, `jsonp`, conditional or bandwidth rate limits.
- AI and LLM policies: `PromptTokenLimit`, `LLMTokenQuota`, `SemanticCacheLookup`/`Populate`, `SanitizeUserPrompt`/`SanitizeModelResponse`.

### Manual Redesign (Tier 4)

These features do not translate directly and require architecture review before migrating:

- Complex inline C# (LINQ, cryptography, `JObject`/`XDocument`, loops, or .NET regex).
- `get-authorization-context` (Credential Manager), `limit-concurrency`, `cross-domain`.
- External Redis caching (`cache-*-value`), durable or ordered `send-one-way-request`, `invoke-dapr-binding`.
- Custom content-safety blocklists, `validate-odata-request`, synthetic GraphQL, SOAP-to-REST auto-conversion.
- Divergent pre-auth Product policies and buffered payloads larger than **30 MB**.
