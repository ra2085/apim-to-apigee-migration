# Azure APIM to Apigee X Migration Toolkit (`apim2apigee`)

> **Experimental Repository (Apache 2.0):** This is an experimental personal repository under `ra2085`, not an official Google product, provided as-is with no SLA or support commitment. Interfaces may change without notice. Review all generated Terraform and proxy files before deploying to production.

A dependency-free, single-binary Go CLI, Terraform starter example, and portable Agent Skills pack for assessing, cataloging, and migrating APIs from Azure API Management (APIM) to Apigee X with Apigee API hub always in the loop.

## Verification Matrix

| Surface | Current Test Coverage | Notes |
| :--- | :--- | :--- |
| Go CLI (`extract`, `assess`, `hub sync`, `scaffold`, `validate`, `secrets-sync`) | Automated unit tests (`httptest`) + offline fixture checks | Pure Go standard library, zero external Go module dependencies |
| Apigee X + API hub Terraform (`poc-quickstart`, `prod-shared-vpc`) | Validated against official docs & CI `terraform validate` | Test in a dedicated POC project before production use |
| Azure APIM extraction | Static offline fixtures + `httptest` + public Microsoft docs | **Not yet validated against a live Azure APIM tenant**; offline reports are watermarked |
| Tier 4 C#, networking, cutover | Manual review required | Scaffolding only; customer owns production validation |

Found a mismatch against a real Azure APIM export? Open an issue using the [live APIM discrepancy template](.github/ISSUE_TEMPLATE/live-apim-discrepancy.md) with **redacted** payloads only.

## Why This Exists

Migrating from Azure APIM to Apigee X spans two distinct concerns: **inventory and governance** (which APIs exist, how complex they are, and what is moving in which wave) and **safe translation** (keeping secrets out of Git and AI prompts, generating clean Native Apigee XML, and retiring the migration tool once cutover finishes).

**Why API hub is always included:** Core Apigee API hub is free. Registering your APIM APIs on day one gives teams a single catalog for discovery, migration tracking, and specification governance while APIs transition across gateways.

## Start Here: 4-Step Journey

1. **Provision** Apigee X (Private Service Connect, no VPC peering CIDR ranges required unless using VPC-SC) and API hub using [examples/poc-quickstart/](examples/poc-quickstart/) (POC), [examples/prod-shared-vpc/](examples/prod-shared-vpc/) (3-step production Shared VPC), or the `apim-network-tf` skill (Q&A or `network-snapshot.yaml`).
2. **Extract & catalog in API hub** (secrets and user emails are scrubbed automatically before saving):
   - From a live Azure APIM instance (read-only metadata only), or
   - From an offline `Azure/apiops` / `Azure/apiops-cli` export folder.
3. **Assess & scaffold** Native Apigee XML bundles (`apiproxy/` and `sharedflowbundle/`). `assess` surfaces **only** the warnings triggered by your actual export.
4. **Validate, deploy & cut over** (transferring secret named values and subscription keys in an isolated runner via `secrets-sync`), then switch your team onto [examples/target-repo/](examples/target-repo/) using standard Apigee tooling (no ongoing dependency on `apim2apigee`).

## Zero-Azure Quickstart

Try the full offline workflow without an Azure subscription using the bundled synthetic fixtures:

```bash
go build -o bin/apim2apigee ./cmd/apim2apigee

# 1. Extract and scrub a synthetic offline APIM export
./bin/apim2apigee extract --from-apiops fixtures/01-standard-rest --out out/inv

# 2. Assess complexity (Tier 1-4), metering, and capacity limits
./bin/apim2apigee assess --inventory out/inv/inventory.json --out out/report

# 3. Preview API hub registration (pass --execute with real --project/--location to push)
./bin/apim2apigee hub sync \
  --inventory out/inv/inventory.json \
  --assessment out/report/assessment.json \
  --project YOUR_APIHUB_PROJECT \
  --location us-central1 \
  --dry-run

# 4. Scaffold Native Apigee XML proxies and run offline validation
./bin/apim2apigee scaffold \
  --inventory out/inv/inventory.json \
  --assessment out/report/assessment.json \
  --out out/proxies
./bin/apim2apigee validate --dir out/proxies --offline
```

Repeat with `fixtures/02-complex-enterprise` to inspect C# `rawxml` parsing, Liquid templates, SOAP-to-REST, workspaces, `<base/>` omission, basepath case-collision detection, and invalid custom key flagging.

## Key Terms (Plain Language)

| Term | Meaning |
| :--- | :--- |
| **Metadata export** | Read-only APIM configuration exported with secrets scrubbed and user contact data omitted (safe for Git and AI assistants). |
| **Secrets manifest** | Metadata-only list (`secrets-manifest.json`) pointing to where secrets live in Azure; contains zero secret values. |
| **Environment group** | Hostname-to-environment routing group in Apigee (external and internal hostnames use separate groups). |
| **PSC networking** | Non-VPC-peered Apigee X (`disable_vpc_peering = true`): connects via Private Service Connect without `/22` CIDR reservations. |
| **Masked KVM** | Encrypted Apigee key-value store with write-only values on read (`maskedValues: true`). |
| **Deployed proxy unit** | One deployed proxy or shared flow revision in one environment in one region (used for Apigee capacity and billing). |

## Documentation

- [Quickstart (Offline, Live ARM & API hub)](docs/quickstart.md)
- [Policy Mapping Matrix & Output Format](docs/policy-matrix.md)
- [Networking, Terraform, Cutover & Tenancy](docs/networking-and-tenancy.md)
- [Security, Secret Separation & Subscription Keys](docs/security-and-keys.md)
- [Day-2 Operations & Maintainability](docs/day2-operations.md)
- [Production Reference & Edge Cases](docs/reference/edge-cases.md)
- [Live Azure APIM Calibration Checklist](docs/reference/live-calibration-checklist.md)
- [ADR, Cutover Runbook & Key-Rotation Templates](templates/)
