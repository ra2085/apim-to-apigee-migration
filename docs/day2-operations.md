# Day-2 Operations & Maintainability

**Core principle:** Retire `apim2apigee` after migration. Your permanent target repository runs on standard Apigee tooling only, with clear support-tier boundaries:

- **Officially supported (Google Cloud Support SLA):** `gcloud`, `gcloud apihub`, Apigee REST APIs, Apigee API hub, Secret Manager, Cloud Logging, Cloud Trace, Cloud Monitoring, and the `hashicorp/google` Terraform provider.
- **Google-maintained Apache 2.0 (best-effort, no SLA):** `apigee/apigeecli`, `GoogleCloudPlatform/cloud-foundation-fabric`, `apigee/apigeelint` (optional), `apigee/apigee-go-gen` (optional), and `GoogleCloudPlatform/apigee-samples` agent skills.

## Target GitOps Repository Layout

Keep API runtime configuration separate from landing-zone Terraform state, and never commit secret values:

```text
api-platform/
├── proxies/<api>/apiproxy/          # One directory per API proxy
├── sharedflows/<sf>/sharedflowbundle/
├── config/
│   ├── org/                         # API products (no secret values)
│   └── env/{dev,stage,prod}/        # Target servers, KVM schemas (keys only), caches, flow hooks
├── specs/<api>/openapi.yaml         # Canonical OpenAPI specs
├── tests/<api>/                     # Contract and smoke tests
├── .github/workflows/deploy.yml     # GitHub Actions starter (Phase 1B)
├── azure-pipelines.yml              # Azure DevOps starter (Phase 1B)
└── AGENTS.md                        # Pinned upstream apigee-samples skill references
```

## CI/CD Pipeline Stages (GitHub Actions & Azure DevOps)

Both starter templates (added in Phase 1B under `examples/target-repo/`) use two CLI binaries (`gcloud` and `apigeecli`) and run:

1. **Lint and validate:** bundle structure, Spectral on `specs/`, optional `apigeelint`.
2. **Content-hash change detection:** skip unchanged proxies so you do not burn revisions against the 250-revision cap.
3. **Keyless auth (WIF/OIDC):** `google-github-actions/auth` on GitHub Actions; `AzureCLI@2` with a WIF-backed ARM service connection (`addSpnToEnvironment: true`) on Azure DevOps. **Note:** Google Cloud WIF enforces a **127-byte `google.subject` limit**; fail fast if longer and use short service-connection names rather than truncating.
4. **Import once:** `gcloud apigee apis import --from-bundle` (or `apigeecli apis create bundle`).
5. **Deploy `dev`** and run contract/smoke tests.
6. **Manual approval** to promote the **exact tested revision** to `stage` and `prod`.
7. **Prune old revisions:** inspect active deployments first and delete undeployed revisions past your retention count (well below 250).
8. **Sync API hub:** update specs and tags via `gcloud apihub` or `apigeecli apihub`.

## Proxy Authoring, API hub, Secrets, Observability & FinOps

- **Authoring:** Maintain migrated proxies as Native XML assisted by pinned upstream `apigee-samples` skills (`apigee-security-engineering`, `apigee-performance-engineering`, `apigee-proxy-review`). Net-new simple REST/AI APIs can use `apigee-go-gen` or Apigee Feature Templates (`gcloud apigee apis import --from-template`). Platform teams own Shared Flows, Flow Hooks, Spaces, CI, and Terraform; app teams own Space-scoped thin proxies, specs, and tests.
- **API hub (always on):** Permanent single catalog, Spectral linting, Specification boost (Preview), dependency tracking, developer portal, and the GA API hub MCP server.
- **Secrets:** Keep Secret Manager as the canonical vault. Sync into masked KVMs via Eventarc/Pub/Sub -> Cloud Run (operate as permanent Day-2 infrastructure with a DLQ, alerting, and rotation SLOs) or CI-driven updates. Evaluate Apigee Auth Manager once it becomes publicly available.
- **Observability:** Cloud Logging (`MessageLogging`, 256 KB log entry limit), Cloud Trace (`TraceConfig` + `TraceCapture`), Apigee Analytics, and tunable placeholder Cloud Monitoring alerts (5xx spikes, p95/p99 latency regression, target timeouts, `protocol.http.TooBigBody`, 429 spikes, TLS cert expiry) calibrated against APIM baselines.
- **FinOps:** Track Standard vs. Extensible metering (5x), `Environment x Region` count, deployed proxy units, revision counts (<250), and retire temporary cross-cloud egress paths after backends move out of Azure.

## Minimal Team RACI

| Activity | Platform Team | App / API Team | Security / NetOps |
| :--- | :---: | :---: | :---: |
| Terraform, VPC/PSC, IAM, WIF | R/A | I | C (A for VPC/IAM policy) |
| Shared Flows, Flow Hooks, Spaces, CI templates | R/A | C | C |
| Proxy logic, OpenAPI specs, API tests | C | R/A | I |
| Secret Manager vault & KMS/rotation policy | C | I | R/A |
| Secret-to-KVM sync runtime & alerts | R/A | I | C |
| API hub catalog governance & FinOps review | R/A | R | C |

## What Can vs. Cannot Be Compressed

| Ready on Day 1 (Pre-Wired) | Cannot Safely Compress |
| :--- | :--- |
| GitOps repo layout and branch rules | Progressive weighted traffic shifting |
| GitHub Actions and Azure DevOps templates | Production soak windows under real load |
| Pinned Terraform baseline and API hub catalog | Client-breaking contract or auth changes |
| Starter alert placeholders and runbooks | Tier 4 C# policy re-architecture |
| Pinned upstream `apigee-samples` skills | Team muscle memory for Debug/Trace and incident response |
