# Apigee Day-2 Target GitOps Repository (Starter Kit)

Copy this directory into your permanent API repository after completing cutover. It has **no dependency on `apim2apigee`** and runs strictly on standard Apigee tooling:

- **Officially supported (Google Cloud Support SLA):** `gcloud`, `gcloud apihub`, Apigee REST APIs, Secret Manager, Cloud Logging/Trace/Monitoring, `hashicorp/google`.
- **Google-maintained Apache 2.0 (best-effort, no SLA):** `apigee/apigeecli` (pinned to `v2.17.0`), `GoogleCloudPlatform/apigee-samples` skills, optional `apigeelint`, optional `apigee-go-gen`.

Keep landing-zone Terraform state in a **separate** repository or state bucket. Never commit plaintext secrets, `.env*` files, private keys, or customer PII.

## Directory Layout

```text
.
├── AGENTS.md                        # Pinned upstream apigee-samples skill references
├── .github/workflows/deploy.yml     # GitHub Actions pipeline (WIF keyless auth)
├── azure-pipelines.yml              # Azure DevOps pipeline (WIF + 127-byte subject guard)
├── proxies/<api>/apiproxy/          # One directory per API proxy (Native XML)
├── sharedflows/<sf>/sharedflowbundle/
├── config/
│   ├── org/                         # API products (explicit environments, no secrets)
│   └── env/{dev,stage,prod}/        # Target servers, KVM schemas (keys only), caches
├── specs/<api>/openapi.yaml         # Canonical API specifications
└── tests/                           # Contract and smoke tests
```

## Setup

1. Pick either `.github/workflows/deploy.yml` (GitHub Actions) or `azure-pipelines.yml` (Azure DevOps) and remove the unused one.
2. Copy `../../scripts/check-public-hygiene.sh` (or your organization's secret-scanning hook plus `gitleaks`) into `scripts/` if this repository is public.
3. Configure Workload Identity Federation (WIF) and repository/environment variables:
   - `GCP_WIF_PROVIDER`, `GCP_SERVICE_ACCOUNT`
   - `APIGEE_ORG_NONPROD`, `APIGEE_ORG_PROD`
   - `APIGEE_ENDPOINT` (optional; default `https://apigee.googleapis.com`)
   - `APIHUB_PROJECT`, `APIHUB_LOCATION`
   - `RETENTION_REVISIONS` (default `20`; keep well below Apigee's 250-revision cap)
4. Configure GitHub Environments (`dev`, `stage`, `prod`) or Azure DevOps Environment approval checks with required human reviewers on `stage` and `prod`.
