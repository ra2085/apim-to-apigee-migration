# Quickstart

Follow this guide to test the CLI on sample data, scan an Azure APIM instance, register APIs in Apigee API hub, generate proxy bundles, and transfer secrets safely.

## Prerequisites

- **Go 1.24 or later** to build the `apim2apigee` binary from source (no external Go modules required).
- **For live Azure scans (optional):** Azure CLI (`az login`) or `AZURE_ACCESS_TOKEN` using a read-only metadata role without secret-read permissions.
- **For API hub sync and server-side validation (optional):** Google Cloud CLI (`gcloud auth application-default login`) or `GOOGLE_OAUTH_ACCESS_TOKEN`.
- **For secret scanning (optional):** `gitleaks`.
- **For provisioning Terraform (optional):** Terraform 1.12.2 or later.

Build the CLI once from the repository root:

```bash
go build -o bin/apim2apigee ./cmd/apim2apigee
```

## 1. Export APIM Metadata

The `extract` command collects read-only configuration and policies. It scrubs sensitive values and omits developer contact data before writing output, and it never calls Azure secret-read endpoints.

=== "Sample Export (No Azure)"

    Run against the bundled sample APIs (or `fixtures/02-complex-enterprise` for advanced patterns):

    ```bash
    ./bin/apim2apigee extract \
      --from-apiops fixtures/01-standard-rest \
      --out out/inv
    ```

=== "Offline APIOps Folder"

    Point at an existing `Azure/apiops` or `Azure/apiops-cli` export folder (both naming styles are supported):

    ```bash
    ./bin/apim2apigee extract \
      --from-apiops ./path/to/export \
      --service my-apim \
      --out out/inv
    ```

=== "Live Azure APIM"

    Read directly from Azure ARM with a read-only metadata identity:

    ```bash
    ./bin/apim2apigee extract \
      --subscription 00000000-0000-0000-0000-000000000000 \
      --resource-group my-rg \
      --service my-apim \
      --out out/inv
    ```

Reports generated from offline exports include the watermark `NOT VALIDATED AGAINST LIVE AZURE APIM`.

## 2. Assess Readiness and Effort

```bash
./bin/apim2apigee assess \
  --inventory out/inv/inventory.json \
  --out out/report
```

This creates `out/report/report.md` and `out/report/assessment.json`. The report groups APIs into complexity tiers (1-4), flags metering and limit impacts, and shows only the warnings triggered by your export.

## 3. Register APIs in Apigee API hub

`hub sync` previews changes by default (`--dry-run`). Pass `--execute` to register APIs and attach migration tracking tags in API hub.

```bash
./bin/apim2apigee hub sync \
  --inventory out/inv/inventory.json \
  --assessment out/report/assessment.json \
  --project my-apihub-host-project \
  --location us-central1 \
  --execute
```

When scanning a live Azure APIM instance, `hub sync` automatically checks whether you already run the built-in Azure APIM plugin for that service. If it finds one, it switches to `--enrich-only` and adds migration tags without creating duplicate API records.

For Data Residency (DRZ) or regional-endpoint setups, pass explicit endpoints:

- `--apihub-endpoint https://apihub.<region>.rep.googleapis.com` (see [API hub regional endpoints](https://docs.cloud.google.com/apigee/docs/apihub/regional-endpoints)).
- `--apigee-endpoint https://<location>-apigee.googleapis.com` on `validate`.

See [Technical Details](reference/technical-details.md) for API hub plugin behavior, the 7 MiB spec upload guard, and override flags (`--enrich-only`, `--tenant-id`, `--no-detect-system-plugin`, `--no-hub`).

## 4. Generate and Validate Proxy Bundles

```bash
./bin/apim2apigee scaffold \
  --inventory out/inv/inventory.json \
  --assessment out/report/assessment.json \
  --out out/proxies

# Local structural and policy checks
./bin/apim2apigee validate --dir out/proxies --offline

# Server-side check against Apigee X (does not save a deployed revision)
./bin/apim2apigee validate --dir out/proxies --org my-apigee-org
```

Pass `--strict` to `validate` to treat unfinished `TODO(apim2apigee)` markers and unresolved `{{...}}` placeholders as errors (exit code `3`).

## 5. Transfer Secrets and Subscription Keys

Run `secrets-sync` only from an isolated, ephemeral runner with short-lived OIDC/WIF credentials. Keep it out of Git checkouts and AI agent sessions. It requires an explicit `--key-mode` (`preserve` or `rotate-pre`).

Review [Security and Subscription Keys](security-and-keys.md) before using `preserve` mode on live keys.

```bash
# Print the audit-log pre-flight checklist before running preserve mode
./bin/apim2apigee secrets-sync --print-preflight --org my-apigee-org

# Preview without reading secret values from Azure
./bin/apim2apigee secrets-sync \
  --subscription 00000000-0000-0000-0000-000000000000 \
  --resource-group my-rg \
  --service my-apim \
  --org my-apigee-org \
  --env prod \
  --key-mode preserve \
  --dry-run

# Transfer values (add --single-key to remove the extra rotation key)
./bin/apim2apigee secrets-sync \
  --subscription 00000000-0000-0000-0000-000000000000 \
  --resource-group my-rg \
  --service my-apim \
  --org my-apigee-org \
  --env prod \
  --key-mode preserve \
  --ack-audit-log-exposure \
  --execute
```

## Exit Codes

| Code | Meaning |
| :--- | :--- |
| `0` | Success |
| `1` | Runtime, I/O, or API error |
| `2` | CLI usage or input error |
| `3` | Blocking validation finding (or unsafe CORS without waiver) |
| `4` | Governance gate failure |
