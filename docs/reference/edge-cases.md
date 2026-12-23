# Production Reference & Edge Cases

Anchored reference linked from `apim2apigee assess` just-in-time warnings and `apim2apigee validate` rules.

## <a id="secret-redaction"></a>Secret Redaction

`extract` uses structural XML redaction (quarantining sensitive headers, query parameters, `authentication-basic`, JWT signing keys, and backend credentials) plus a stdlib regex guard and strips OpenAPI JSON `example`/`examples`. Plain named values (`secret: false`) matching sensitive names are also quarantined. Always run `gitleaks` in CI as an external check.

## <a id="basepath"></a>BasePath Case Sensitivity & Empty Paths

Azure APIM matches URL paths case-insensitively and allows empty `path: ""` and shared paths for header/query versioning. Apigee `BasePath` matching is **case-sensitive** and must be unique across all environments attached to an Environment Group. Split colliding APIs across separate Environment Groups or route header/query-versioned APIs through a single router proxy.

## <a id="standard-vs-extensible"></a>Standard vs. Extensible Metering

Attaching any Flow Hook to an environment marks every proxy in that environment as Extensible. If you have anonymous or JWT-only APIs eligible for Standard metering, place them in a separate Flow-Hook-free environment and inline common headers via `HTTPModifier`.

## <a id="fragments"></a>Policy Fragments & `<base/>` Inheritance

APIM expands `<base/>` in place across `Operation -> API -> Product -> Workspace -> Global` and lets child scopes omit or reorder `<base/>`. Apigee Flow Hooks cannot be bypassed. Promote a Global policy to a Flow Hook only when zero APIs in the environment omit or reorder `<base/>`, vary by workspace, or require Standard metering.

## <a id="revisions"></a>Revisions

Apigee deploys only one active revision per proxy/environment (`;rev=N` is not native). `extract` skips non-current revisions by default; migrate active canary revisions as separate proxies or environments.

## <a id="spec-export"></a>Spec Export & <a id="openapi-31"></a>OpenAPI 3.1

Apigee validates OpenAPI 3.1 uploads by default (YAML **3 MiB**, JSON **15 MiB**; opt-out `treatResourceFileValidationErrorsAsWarnings=true`). Convert oversized YAML specs to JSON before import.

## <a id="named-values"></a>Named Values Containing Expressions

Apigee KVMs and Property Sets store literal strings and do not evaluate embedded C# `@(...)` expressions dynamically. Rewrite expression-valued named values into `MessageTemplate` or Rhino JS policies.

## <a id="self-hosted"></a>Self-Hosted Gateways

APIs deployed solely to Azure APIM self-hosted gateways cannot be served by a single cloud-only gateway unless clients can reach Apigee X (over VPN/Interconnect) or you deploy **Apigee Hybrid** (Enterprise / Enterprise Plus). Use `apim2apigee hub sync` (Path B) to ensure they appear in API hub.

## <a id="limits"></a>Runtime & Fault-Handling Traps

- **Buffered payload cap:** 30 MB on Apigee X (enable streaming on both endpoints for larger payloads; avoid any body-reading policy on streamed paths).
- **Backend 4xx/5xx routing:** APIM `forward-request fail-on-error-status-code` defaults to `false` (4xx/5xx runs `outbound`). Apigee `success.codes` defaults to `1xx,2xx,3xx`. `scaffold` sets `success.codes` to match APIM.
- **Asymmetric `FaultRules`:** `ProxyEndpoint` evaluates bottom-up; `TargetEndpoint` evaluates top-down. Never place `RaiseFault` inside `FaultRules` or `DefaultFaultRule`.
- **Outbound query encoding:** Apigee percent-encodes RFC 3986 sub-delims such as `,` to `%2C` in outbound query strings by default on Apigee X.
- **Shadow/replay testing:** Cloud ALB `requestMirrorPolicy` does not support PSC, Internet, or Serverless NEGs. Restrict replay diffs to idempotent `GET`/`HEAD` requests captured in staging.
- **Rollback symmetry:** Rolling back a proxy revision does not revert shared KVMs, Property Sets, TargetServers, Shared Flows, Flow Hooks, API Products, or deleted keys. Version shared resources immutably per release.
