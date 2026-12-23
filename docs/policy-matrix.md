# Policy Mapping Matrix & Output Format

## Why Native Apigee XML (Not AFT YAML)

`apim2apigee scaffold` emits **Native Apigee XML** (`apiproxy/` and `sharedflowbundle/`). It preserves full Apigee X feature support (Shared Flows, binary `.jar` resources, proxy-level streaming properties, dual-mode conditional flows, `PostClientFlow`, `EventFlow` keep-alive/error elements, and offline validation/linting). Teams that prefer YAML in Git can run `apigee/apigee-go-gen transform` externally.

## Standard vs. Extensible Metering (5x Multiplier)

Under Pay-as-you-go and Subscription 2024, Extensible proxy calls meter at up to **5x** Standard calls (`$100/$80/$64` vs. `$20/$16/$13` per 1M calls on PAYG tiers; confirm current pricing).

**18 Standard Apigee X policies:** `AccessControl`, `AssertCondition`, `CORS`, `DecodeJWT`, `ExternalCallout`, `GraphQL`, `HMAC`, `HTTPModifier`, `JSONtoXML`, `MessageValidation`, `OASValidation`, `PublishMessage`, `RaiseFault`, `ReadPropertySet`, `SpikeArrest`, `VerifyIAM`, `VerifyJWT`, `XMLtoJSON`.

Common policies such as `VerifyAPIKey`, `OAuthV2`, `AssignMessage`, `Quota`, `KeyValueMapOperations`, `FlowCallout`, `MessageLogging`, `ExtractVariables`, `ResponseCache`, `Javascript`, `JavaCallout`, `ServiceCallout`, `EventFlow`, `PromptTokenLimit`, and `LLMTokenQuota` are **Extensible**. Standard proxies cannot belong to API Products, and attaching **any** Flow Hook upgrades every proxy in that environment to Extensible. Isolate Standard anonymous proxies in a Flow-Hook-free environment.

## Policy Fidelity Matrix

### Tier A: Direct / Deterministic

| Azure APIM Policy | Apigee X Target | Key Notes |
| :--- | :--- | :--- |
| `set-header`, `set-query-parameter`, `set-method`, `set-status` | `AssignMessage` (or `HTTPModifier` for Standard) | Never emit empty `<Remove><Headers/>`; escape literal `{`/`}`. |
| `cors` | `CORS` | Hard-fails `*` + `allow-credentials="true"` (Apigee reflects arbitrary origins verbatim). |
| `ip-filter` | **Google Cloud Armor** | Emits a `TODO`; do not use `AccessControl` `X_FORWARDED_FOR_LAST_IP` behind Cloud LB. |
| `check-header` | `<Condition>` / `AssertCondition` + `RaiseFault` | Check `.values.count > 1` for duplicate headers. |
| `validate-jwt` (static) | `VerifyJWT` | `continueOnError="false"`, hardcoded `<Algorithm>`, static `<JWKS uri>`, `wantFaultIfUnresolved="true"`. |
| `authentication-basic` | `BasicAuthentication` | Read credentials from `private.*` (masked KVM). |
| `authentication-certificate` | `TargetServer` / `SSLInfo` (`ClientAuthEnabled`) | Bind via `ref://` Keystore/Truststore references. |
| `rewrite-uri` (simple) | `AssignMessage` (`target.url`) | Sets `target.copy.pathsuffix=false` only when rewriting. |
| `return-response` / `mock-response` | `RaiseFault` / `noroute` + `AssignMessage` | Set `createNew="true"` on `noroute` loopback, gated off `OPTIONS` preflight. |
| `set-backend-service` (static) | `HTTPTargetConnection` / `TargetServer` | Set `SSLInfo` `Enforce=true` and explicit `TrustStore` for HTTPS. |
| `cache-lookup` / `cache-store` / `cache-remove-value` | `ResponseCache` / `InvalidateCache` | Place after auth; 256 KB L2 entry cap; set `ExcludeErrorResponse=true`. |
| `xml-to-json` / `json-to-xml` / `xsl-transform` | `XMLToJSON` / `JSONToXML` / `XSLTransform` | Verify single-element array and attribute-prefix parity. |
| `rate-limit*` / `quota*` (unconditional, calls-only) | `Quota` (`Distributed=true`, `Synchronous=false`) | Use `Quota` (not `SpikeArrest`) for burst parity; APIM `quota*` returns `403` vs. Apigee `429`. |

Note: Azure APIM has no built-in `mask-subscription-key` policy; keys are removed via `set-header` / `set-query-parameter` with `exists-action="delete"`.

### Tier B: Semantic-Gap / Assisted (Translated via `apim-translate`)

Includes `choose`/`when`, `send-request` (`ServiceCallout` with `clearPayload="true"`), simple `send-one-way-request`, `retry` (`LoadBalancer` requires >= 2 `TargetServer`s), Liquid `set-body`, C# `set-variable`, dynamic/pool `set-backend-service`, `authentication-managed-identity`, `validate-*` (gate behind `Content-Type` allowlist), `include-fragment`, `forward-request`, `trace` (`TraceCapture`), `emit-metric` (`DataCapture`), `log-to-eventhub` (`PublishMessage` in `PostClientFlow`), `jsonp`, `validate-client-certificate` (Cloud LB mTLS), `validate-azure-ad-token` (`VerifyJWT`), `validate-graphql-request` (`GraphQL` + introspection block), conditional/bandwidth rate limits, and AI/LLM policies (`PromptTokenLimit`, `LLMTokenQuota`, `SemanticCacheLookup`/`Populate`, `SanitizeUserPrompt`/`SanitizeModelResponse`).

### Tier C: Non-Translatable / Manual Re-Architecture (Auto Tier 4)

Complex C# (LINQ, `System.Security.Cryptography`, `JObject`/`XDocument`, loops, .NET regex), `get-authorization-context` (Credential Manager), `limit-concurrency`, external Redis `cache-*-value`, durable/ordered `send-one-way-request`, `invoke-dapr-binding`, custom content-safety blocklists, `validate-odata-request`, synthetic GraphQL, SOAP-to-REST auto-conversion, `cross-domain`, divergent pre-auth Product policies, and buffered payloads exceeding **30 MB**.

## Two-Wave Migration Strategy

- **Wave 1 (Lift & Harden - default):** Preserves wire compatibility while applying safe Apigee runtime/security defaults (`private.*`, `AssignMessage` in `FaultRules`, `SSLInfo` `Enforce=true`, `VerifyJWT` hardening, aligned timeouts, Cloud Armor for `ip-filter`), plus three mandatory Wave 1 gates: hard-fail `CORS` `*` + `AllowCredentials=true` without a signed waiver, `Content-Type` gating on threat-protection proxies, and duplicate-JSON protection on fields read via `ExtractVariables` for authorization.
- **Wave 2 (Modernize - post-cutover):** Header renames (`Ocp-Apim-Subscription-Key` -> `x-api-key`), dropping query-parameter keys, standardized error envelopes (e.g., RFC 9457), `403` -> `429` quota status, strict `OASValidation`, removing `<base/>` bypasses, and header/query -> path versioning.
