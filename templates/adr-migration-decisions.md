# ADR: Azure APIM to Apigee X Migration Decisions

- **Status:** Draft
- **Date:** YYYY-MM-DD
- **Owners:** Platform Team / API Team / Security & NetOps
- **Track:** POC | Production Migration

## 1. Context

- Source Azure APIM service(s) and SKU(s):
- Total APIs (Tier 1 / 2 / 3 / 4):
- Workspaces count (check against 20 Apigee Spaces/org limit):
- Compliance constraints (VPC-SC, DRZ, strict CMEK):
- Live-tenant calibration completed? Yes (date) | No (offline export only)

## 2. Irreversible Day-0 Infrastructure Decisions

| Decision | Chosen Value | Notes / Reversibility |
| :--- | :--- | :--- |
| Billing & org tier | `EVALUATION` / `PAYG` (`INTERMEDIATE` or `COMPREHENSIVE`) / `SUBSCRIPTION` | Eval cannot upgrade in place; paid orgs default to 7-day soft-delete |
| Networking mode | Non-peered PSC (`disable_vpc_peering = true`) / Peered (VPC-SC) | Immutable after org creation |
| Analytics region & DRZ | `<region>` / DRZ `enabled\|disabled` | Immutable; check API hub regional endpoint & plugin support |
| CMEK | Enabled / Disabled | Immutable; API hub strict CMEK requires `disable_search = true` |
| API hub host project | Dedicated host project (per VPC-SC perimeter) / Co-located throwaway | 7-day reprovision wait after deprovisioning |

## 3. Tenancy & Metering

- Chosen topology: T4 (multi-org by SDLC/compliance) + T3 (shared env + Spaces) + optional T2 (dedicated env).
- Flow Hook isolation decision (avoid upgrading anonymous Standard proxies to Extensible 5x metering):
- Shared KVM vs. proxy-scoped KVM isolation decision:

## 4. Networking & Cutover Pattern

- Active quadrants (`Ext->Ext`, `Ext->Int`, `Int->Ext`, `Int->Int`):
- Existing landing zone integration (`none`, `cff_fast`, `custom`):
- Cross-cloud connectivity (HA VPN / Cross-Cloud Interconnect / public) and region:
- Single-hostname cutover strategy (existing L7 edge router / Cloud XLB strangler / APIM strangler / split hostname):
- Timeout chain: Cloud LB `timeoutSec` (`>= 75s`) > Apigee `io.timeout.millis` (`55s`).

## 5. Subscription Keys & Secrets

- Chosen `--key-mode`: `preserve` (dual-key `K` + `K_new`) | `preserve --single-key` | `rotate-pre`.
- Org-admin audit-log pre-flight checklist completed (`_Required` 400-day retention, custom sink exclusions, `viewer`/`logging.viewer` IAM review): Yes / N/A.
- Target date to retire legacy keys `K` (if dual-key):
- Key Vault-backed secrets plan (direct migration into Secret Manager):

## 6. API hub Registration

- Mode: Path B (`apim2apigee` custom plugin) | Path A (`system-azure-apim` + `--enrich-only`).
- Permanent source of truth: Git + `inventory.json` (API hub synced as governance catalog).

## 7. Accepted Risks & Follow-Ups

- Deferred Wave 2 breaking modernizations:
- Deferred Tier 4 re-architectures:
- Out-of-scope workstreams tracked separately (Developer Portal, WAF rule parity, DNS TTL/CAA/TLS, cross-cloud egress cost model):
