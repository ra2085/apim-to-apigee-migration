# Quickstart

## Prerequisites

- Go 1.24+ (to build from source; no external Go dependencies are downloaded).
- Optional for live Azure extraction: Azure CLI (`az login`) or `AZURE_ACCESS_TOKEN` with a **read-only metadata** role (no `listSecrets` or `listValue`).
- Optional for API hub sync and server-side validation: Google Cloud CLI (`gcloud auth application-default login`) or `GOOGLE_OAUTH_ACCESS_TOKEN`.
- Optional for CI/local secret scanning: `gitleaks`.
- Optional for infrastructure provisioning: Terraform `>= 1.12.2`.

## Option A: Offline Export (`apiops` / `apiops-cli`)

`extract` accepts both legacy `Azure/apiops` (space-separated folders such as `named values/`, `policy fragments/`, `version sets/`) and `Azure/apiops-cli` (camelCase folders such as `namedValues/`, `policyFragments/`, `versionSets/`).

```bash
apim2apigee extract --from-apiops ./path/to/export --service my-apim --out out/inv
```

Reports produced from offline exports are watermarked `NOT VALIDATED AGAINST LIVE AZURE APIM`.

## Option B: Live Azure APIM (Read-Only ARM REST)

`extract` queries Azure ARM (`api-version=2024-05-01`) requesting `?format=xml` for policies and explicitly enumerating `/workspaces/{ws}/...`. It **never** calls `:listSecrets` or `:listValue`.

```bash
apim2apigee extract \
  --subscription 00000000-0000-0000-0000-000000000000 \
  --resource-group my-rg \
  --service my-apim \
  --out out/inv
```

## Register in Apigee API hub

`hub sync` defaults to `--dry-run`. Pass `--execute` to create the custom `USER_OWNED` plugin (`apim2apigee`), plugin instance, and `API`-scoped migration attributes, then push one API per `:collectApiData` call (raw specs over 7 MiB are skipped with a warning to stay within API hub's 10 MB limit after base64 expansion). When running against a live ARM inventory, `hub sync` automatically checks `ListPluginInstances` for an existing `system-azure-apim` instance matching the same Azure service and switches to `--enrich-only` (PATCHing `API`-scoped `migration-*` attributes only). Pass `--enrich-only` explicitly, `--tenant-id` to disambiguate, or `--no-detect-system-plugin` to skip detection.

```bash
apim2apigee hub sync \
  --inventory out/inv/inventory.json \
  --assessment out/report/assessment.json \
  --project my-apihub-host-project \
  --location us-central1 \
  --execute
```

For Data Residency (DRZ) or regional-endpoint deployments, pass explicit endpoints:

- `--apihub-endpoint https://apihub.<region>.rep.googleapis.com` (check supported regional endpoints in the [API hub docs](https://docs.cloud.google.com/apigee/docs/apihub/regional-endpoints)).
- `--apigee-endpoint https://<location>-apigee.googleapis.com` on `validate`.

Note: API hub does not support creating plugin instances when DRZ is enabled on the Apigee organization. Use `--no-hub` only as an escape hatch for offline CI or unsupported strict-in-transit DRZ regions.

## Assess, Scaffold & Validate

```bash
apim2apigee assess --inventory out/inv/inventory.json --out out/report
apim2apigee scaffold --inventory out/inv/inventory.json --assessment out/report/assessment.json --out out/proxies

# Offline XML/AST checks
apim2apigee validate --dir out/proxies --offline

# Server-side validation against Apigee X (does not import a persistent revision)
apim2apigee validate --dir out/proxies --org my-apigee-org
```

Pass `--strict` to `validate` to treat pending `TODO(apim2apigee)` markers and unresolved `{{...}}` placeholders as errors (exit code `3`).

## Transfer Secret Named Values & Subscription Keys (`secrets-sync`)

Run `secrets-sync` **only** from an ephemeral, isolated runner (zero Git checkout, zero AI agent access, zero plaintext disk writes, short-lived OIDC/WIF tokens). It requires an explicit `--key-mode` (`preserve` or `rotate-pre`).

```bash
# Print the org-admin gcloud audit-log checklist first when using preserve mode
apim2apigee secrets-sync --print-preflight --org my-apigee-org

# Dry-run (never calls :listValue or :listSecrets)
apim2apigee secrets-sync \
  --subscription 00000000-0000-0000-0000-000000000000 \
  --resource-group my-rg --service my-apim \
  --org my-apigee-org --env prod \
  --key-mode preserve --dry-run

# Execute (add --ack-audit-log-exposure after completing the checklist; add --single-key to delete K_new)
apim2apigee secrets-sync \
  --subscription 00000000-0000-0000-0000-000000000000 \
  --resource-group my-rg --service my-apim \
  --org my-apigee-org --env prod \
  --key-mode preserve --ack-audit-log-exposure --execute
```

## Exit Codes

| Code | Meaning |
| :- | :--- |
| `0` | Success |
| `1` | Runtime, I/O, or API error |
| `2` | CLI usage or input error |
| `3` | Blocking validation finding (or insecure CORS without waiver) |
| `4` | Governance gate failure |
