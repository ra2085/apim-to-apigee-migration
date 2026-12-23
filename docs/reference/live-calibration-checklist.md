# Live Azure APIM Tenant Calibration Checklist

This repository was developed against public Microsoft documentation, static offline fixtures, and `httptest.Server` unit tests. Before removing the offline-only label in `README.md` or promoting past experimental POCs, validate **at least one** real Azure APIM tenant export using the checks below.

**Never commit or attach unredacted customer exports, secrets, SAS URLs, emails, or tenant IDs.** Report discrepancies using [live-apim-discrepancy.md](https://github.com/ra2085/apim-to-apigee-migration/blob/main/.github/ISSUE_TEMPLATE/live-apim-discrepancy.md).

## 1. Read-Only Extraction (`extract`)

Run with the read-only **Azure Metadata Reader** identity (no `listSecrets` or `listValue`):

```bash
apim2apigee extract \
  --subscription <SUB_ID> --resource-group <RG> --service <APIM_NAME> \
  --out /tmp/calib-inv --json
```

Verify:

- [ ] `GET .../policies/policy?format=xml` XML-escapes C# `<`, `>`, and `&` as expected on the target APIM SKU (Developer, Basic, Standard, Premium, BasicV2, StandardV2, PremiumV2).
- [ ] `GET .../apis/{id}?export=true&format=openapi+json-link` (and `wsdl-link` for SOAP) returns one of the three supported envelope shapes (`{value:{link}}`, `{properties:{value:{link}}}`, or `{link}`), and the 5-minute SAS blob URL is never printed in logs or errors.
- [ ] `GET .../workspaces` returns expected workspaces and workspace-scoped APIs, products, named values, policy fragments, and subscriptions (and returns `403`/`404` cleanly on SKUs without workspaces).
- [ ] Non-current revisions (`;rev=N` vs. `;Rev=N` casing) are filtered properly.
- [ ] `GET .../service/{name}` behavior for custom CA certificates (`encodedCertificate`) and hostname configurations matches the model.
- [ ] `OData`, `GraphQL`, `gRPC`, `WebSocket`, and `MCP` API `type` / `apiType` fields parse accurately.
- [ ] Run external `gitleaks detect --no-git --source /tmp/calib-inv` and confirm zero leaked secrets, SAS signatures, or developer emails.

## 2. Offline `Azure/apiops-cli` Adapter

- [ ] Compare a real `Azure/apiops-cli` export folder against `internal/extract/apiops.go` directory alias detection (`namedValues/`, `policyFragments/`, `versionSets/`, `workspaces/`).
- [ ] Check whether any newer stable Azure APIM ARM `api-version` past `2024-05-01` or Key Vault `7.6` is available and required.

## 3. Isolated `secrets-sync` (Non-Prod / Test Tenant Only)

- [ ] Verify whether `backends/listSecrets`, `loggers/listSecrets`, and `caches/listSecrets` exist and return values in the target `api-version` (for Phase 2 planning).
- [ ] Verify `POST .../namedValues/{id}/listValue` writes into a masked KVM (`maskedValues: true`).
- [ ] Verify `POST .../subscriptions/{sid}/listSecrets` returns `{primaryKey, secondaryKey}` and `suspended` keys are revoked with empty `application/octet-stream` `POST` before binding API Products.

## 4. API hub Path A & Apigee X Live Verification

- [ ] If the built-in `system-azure-apim` plugin instance is configured, confirm `hub sync --execute` detects it via `ListPluginInstances` and switches cleanly to `--enrich-only` without creating duplicates.
- [ ] Record the actual `additionalConfig` keys emitted by `system-azure-apim` if `matchesAzureService` needs an additional key alias.
- [ ] Confirm PAYG Shared Flows cap (`75` vs. `150`) and proxy-scoped KVM cap on your target org tier.
