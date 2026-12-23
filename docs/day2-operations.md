# Day-2 Operations

Retire `apim2apigee` once cutover finishes. Your permanent API repository runs on standard Apigee tooling only, with clear support boundaries:

- **Covered by Google Cloud Support SLA:** `gcloud`, `gcloud apihub`, Apigee REST APIs, Apigee API hub, Secret Manager, Cloud Logging, Cloud Trace, Cloud Monitoring, and the `hashicorp/google` Terraform provider.
- **Google-maintained Apache 2.0 (best-effort, no SLA):** `apigee/apigeecli`, `GoogleCloudPlatform/cloud-foundation-fabric`, optional `apigee/apigeelint`, optional `apigee/apigee-go-gen`, and `GoogleCloudPlatform/apigee-samples` agent skills.

## Target GitOps Repository

Keep API proxy configuration separate from landing-zone Terraform state, and never commit secret values. Copy [examples/target-repo/](https://github.com/ra2085/apim-to-apigee-migration/tree/main/examples/target-repo) as your starting point:

```text
api-platform/
├── proxies/<api>/apiproxy/          # One directory per API proxy
├── sharedflows/<sf>/sharedflowbundle/
├── config/
│   ├── org/                         # API products (no secret values)
│   └── env/{dev,stage,prod}/        # Target servers, KVM schemas (keys only), caches, flow hooks
├── specs/<api>/openapi.yaml         # Canonical OpenAPI specs
├── tests/<api>/                     # Contract and smoke tests
├── .github/workflows/deploy.yml     # GitHub Actions starter
├── azure-pipelines.yml              # Azure DevOps starter
└── AGENTS.md                        # Pinned upstream apigee-samples skill references
```

## CI/CD Pipeline Flow

Both starter workflows (GitHub Actions and Azure DevOps) use `gcloud` and `apigeecli` to run the same eight stages:

1. **Validate:** Check bundle structure, lint OpenAPI specs with Spectral, and optionally run `apigeelint`.
2. **Detect changes:** Skip unchanged proxies using content hashes so you do not create unnecessary revisions.
3. **Authenticate without static keys:** Use Workload Identity Federation (OIDC). In Azure DevOps, keep service-connection names short because Google Cloud WIF enforces a 127-byte `google.subject` limit (the template fails fast if exceeded).
4. **Import once:** Import each changed proxy bundle once to create a single tested revision.
5. **Deploy to `dev`:** Deploy and run contract and smoke tests.
6. **Promote with approval:** Require manual approval to promote the exact same revision to `stage` and `prod`.
7. **Prune old revisions:** Check active deployments first and delete old undeployed revisions to stay well under Apigee's 250-revision limit.
8. **Update API hub:** Sync updated specs and tags via `gcloud apihub` or `apigeecli apihub`.

## Ongoing Maintenance

- **Authoring proxies:** Platform teams own shared flows, Flow Hooks, Spaces, CI/CD, and Terraform. App teams own Space-scoped proxies, specs, and tests, using pinned upstream skills from `GoogleCloudPlatform/apigee-samples` (`apigee-security-engineering`, `apigee-performance-engineering`, `apigee-proxy-review`). For net-new simple REST or AI APIs, teams can also use Apigee Feature Templates (`gcloud apigee apis import --from-template`) or `apigee-go-gen`. See [Technical Details](reference/technical-details.md#bundle-format-and-yaml-options).
- **API catalog:** Keep Apigee API hub as the single catalog for specs, Spectral linting, dependency tracking, developer portal publishing, and the API hub MCP server.
- **Secrets:** Keep Secret Manager as the source of truth. Sync updates into masked KVMs via CI/CD or an Eventarc/Cloud Run worker (with a dead-letter queue, alerts, and rotation SLOs).
- **Observability:** Combine Cloud Logging (`MessageLogging`, 256 KB entry cap), Cloud Trace, and Apigee Analytics. Add Cloud Monitoring alerts for 5xx spikes, latency regressions, target timeouts, oversized payloads, 429 spikes, and TLS certificate expiry, tuned against your APIM baselines.
- **Cost hygiene:** Monitor Standard vs. Extensible call ratios (5x), active `Environment x Region` counts, deployed proxy units, and retained revisions (<250). Remove temporary cross-cloud routing once backends move out of Azure.

## Team Ownership (RACI)

| Activity | Platform Team | App / API Team | Security / NetOps |
| :--- | :---: | :---: | :---: |
| Terraform, networking, IAM, WIF | R/A | I | C (A for policy) |
| Shared flows, Flow Hooks, Spaces, CI templates | R/A | C | C |
| Proxy logic, OpenAPI specs, tests | C | R/A | I |
| Secret Manager vault and rotation policy | C | I | R/A |
| Secret-to-KVM sync and alerts | R/A | I | C |
| API hub governance and cost review | R/A | R | C |

## What You Can Pre-Wire vs. What Still Takes Time

| Ready on Day 1 | Cannot Safely Skip |
| :--- | :--- |
| GitOps repo layout and branch rules | Gradual weighted traffic shifting |
| GitHub Actions and Azure DevOps templates | Production soak periods under real load |
| Pinned Terraform and API hub setup | Client-breaking contract or auth changes |
| Starter alerts, runbooks, and templates | Tier 4 custom C# redesign |
| Pinned upstream `apigee-samples` skills | Team practice with debugging and incident response |
