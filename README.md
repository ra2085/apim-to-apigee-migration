# <img src="docs/img/Apigee-512-color.png" alt="Apigee Logo" width="40" style="vertical-align: middle; margin-right: 8px;" /> Azure APIM to Apigee X

[![Documentation](https://img.shields.io/badge/docs-GitHub_Pages-blue.svg)](https://ra2085.github.io/apim-to-apigee-migration/)
[![License](https://img.shields.io/badge/License-Apache%202.0-blue.svg)](LICENSE)

Plan, test, and run a migration from Azure API Management (APIM) to Apigee X without rewriting every API at once or breaking existing clients.

Read the full guides at **[https://ra2085.github.io/apim-to-apigee-migration/](https://ra2085.github.io/apim-to-apigee-migration/)**.

---

## What You Get

| Goal | How This Toolkit Helps |
| :--- | :--- |
| **Keep clients running** | Keep existing subscription keys during cutover, or issue replacement keys upfront, without sending secrets to Git or AI tools. |
| **See every API on day one** | Register your APIM catalog in Apigee API hub (core tier is free) to track ownership, specs, and migration waves in one place. |
| **Know effort before moving** | Scan a read-only export to flag policy gaps, metering impact, and capacity limits that affect your actual APIs. |
| **Stand up Apigee X cleanly** | Start with ready-to-run Terraform templates for a POC or production Shared VPC, plus an interactive network-sizing skill. |
| **Move in small waves** | Generate ready-to-deploy Apigee proxy bundles and shift traffic one API or path at a time. |
| **Drop the migration tool later** | Hand off to a starter GitOps repo built on standard Apigee tooling (`gcloud` and `apigeecli`) with GitHub Actions or Azure DevOps. |

---

## How the Migration Works

1. **Provision the foundation.** Set up Apigee X with Private Service Connect (no VPC peering needed unless you use VPC Service Controls) and Apigee API hub using [examples/poc-quickstart/](examples/poc-quickstart/) or [examples/prod-shared-vpc/](examples/prod-shared-vpc/).
2. **Inventory and catalog.** Export read-only APIM metadata (from a live instance or an offline `Azure/apiops` export) with secrets removed automatically, then register those APIs in API hub.
3. **Assess and generate.** Review the migration report for complexity, cost, and warnings triggered by your APIs. Generate ready-to-deploy proxy bundles and shared flows, then refine complex policies with the included AI agent skills.
4. **Validate, transfer keys, and cut over.** Run offline and server-side checks, move subscription keys and secret values directly from Azure to Apigee in an isolated runner, shift traffic gradually, and move ongoing updates into [examples/target-repo/](examples/target-repo/).

---

## Try It Without Azure

Run the full offline flow against the bundled sample APIs. You only need Go 1.24 or later.

```bash
go build -o bin/apim2apigee ./cmd/apim2apigee

# 1. Read the sample APIM export and strip secrets
./bin/apim2apigee extract --from-apiops fixtures/01-standard-rest --out out/inv

# 2. Generate the complexity, metering, and readiness report
./bin/apim2apigee assess --inventory out/inv/inventory.json --out out/report

# 3. Preview API hub registration (dry-run; no cloud calls made)
./bin/apim2apigee hub sync \
  --inventory out/inv/inventory.json \
  --assessment out/report/assessment.json \
  --project YOUR_APIHUB_PROJECT \
  --location us-central1 \
  --dry-run

# 4. Generate Apigee proxy bundles and validate them locally
./bin/apim2apigee scaffold \
  --inventory out/inv/inventory.json \
  --assessment out/report/assessment.json \
  --out out/proxies
./bin/apim2apigee validate --dir out/proxies --offline
```

To see how the report flags complex APIs (custom C# policies, templates, SOAP, workspaces, and naming collisions), run the same commands with `fixtures/02-complex-enterprise`.

---

## Guides and Templates

- [Quickstart](docs/quickstart.md): offline exports, live read-only Azure scans, API hub sync, validation, and secret transfer.
- [AI-Assisted Quickstart](docs/ai-quickstart.md): assistant setup (Antigravity CLI, Gemini CLI, Claude Code, Cursor, Codex), sample prompts, and safety boundaries.
- [Networking, Cutover, and Tenancy](docs/networking-and-tenancy.md): external and internal traffic patterns, Shared VPC, gradual cutover, and org sizing.
- [Security and Subscription Keys](docs/security-and-keys.md): keeping or rotating consumer keys, secret separation, and least-privilege roles.
- [Policy Coverage and Migration Waves](docs/policy-matrix.md): which APIM policies translate directly, which need review, and how to split Wave 1 from modernization.
- [Day-2 Operations](docs/day2-operations.md): target repository layout, CI/CD pipelines, monitoring, and team ownership after cutover.
- [Technical Reference](docs/reference/technical-details.md): verification status, bundle format and YAML options, API hub internals, and sizing formulas.
- [Edge Cases](docs/reference/edge-cases.md) and [Live Calibration Checklist](docs/reference/live-calibration-checklist.md).
- [Planning Templates](templates/): architecture decision record, cutover runbook, and key-rotation notice.

---

## Status and License

This is an experimental personal repository under `ra2085`, licensed under [Apache 2.0](LICENSE). It is not an official Google product and comes with no SLA or support commitment.

It has been verified against automated unit tests, sample offline exports, and `terraform validate`. It has **not yet been validated against a live Azure APIM tenant**, and reports generated from offline exports carry a watermark until live validation is complete. Review all generated Terraform and proxy files before deploying to production, and report any mismatch using the [live APIM discrepancy template](.github/ISSUE_TEMPLATE/live-apim-discrepancy.md) with redacted payloads only.
