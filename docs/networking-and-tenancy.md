# Networking, Terraform, Cutover & Tenancy

## The 3-Leg Composable Networking Model

**One Apigee X organization** can serve all four traffic quadrants simultaneously. Separate external and internal exposure using distinct **Environment Groups** (distinct hostnames) and enforce explicit host-rule allowlists on the External Load Balancer URL map so internal hostnames cannot be reached externally.

```text
  External Caller --> [1A External ALB + PSC NEG] --\                     /--> [3A Public / Static NAT IP] --> Public Backend
                                                     +--> [2 Apigee X] --+---> [3B PSC Endpoint + ILB]     --> GCP Private Backend
  Internal Caller --> [1B Internal ALB + PSC NEG] --/     (2A PSC / 2B)   \--> [3C PSC + Hybrid NEG + VPN] --> Azure/On-Prem Backend
```

- **Leg 1 (Northbound):** `1A External` (Global External ALB + PSC NEG + Cloud Armor; Regional External ALB + self-managed cert for DRZ); `1B Internal` (Regional or Cross-Region Internal ALB + PSC NEG + self-managed cert + `REGIONAL_MANAGED_PROXY` subnet); `1C Direct PSC` (L4 only, no WAF/mTLS/URL map; block on mTLS environments).
- **Leg 2 (Core + VPC + API hub):** `2A Non-peered` (**default**, `disable_vpc_peering = true`, zero `/22` CIDR ranges); `2B Peered` (**required when VPC-SC is enabled on the Apigee project**; `/22` + `/28` per instance, container sizing `/20` to `/16`, export custom routes + Cloud NAT / Secure Web Proxy for Entra ID JWKS because VPC-SC blocks public internet egress); `2C API hub` (always provisioned).
- **Leg 3 (Southbound):** `3A Public` (direct egress or static Apigee NAT IPs); `3B Internal GCP` (PSC Endpoint Attachment -> Producer Service Attachment -> Producer ILB + Apigee DNS peering zone); `3C Internal Azure/On-Prem` (same PSC chain -> Regional ILB or Regional Internal Proxy NLB for TLS passthrough/mTLS -> **Hybrid Connectivity NEG** `NON_GCP_PRIVATE_IP_PORT` -> Cloud Router **global dynamic routing** -> HA VPN / Cross-Cloud Interconnect).

| Quadrant | Leg 1 | Leg 3 | Env Group | Key Caveats |
| :--- | :--- | :--- | :--- | :--- |
| **External -> External** | `1A` | `3A` | `ext-*` | Add static NAT IP if Azure backend uses IP allowlisting. |
| **External -> Internal** | `1A` | `3B` or `3C` | `ext-*` | WAF + URL-map host allowlist; `roles/dns.peer` on Shared VPC host project. |
| **Internal -> External** | `1B` / `1C` | `3A` | `int-*` | Under VPC-SC (`2B`), route internet via Cloud NAT / Secure Web Proxy. |
| **Internal -> Internal** | `1B` / `1C` | `3B` or `3C` | `int-*` | Same-region Hybrid NEG + LB + VPN/Interconnect; advertise proxy-only subnet CIDR. |

### Critical Networking Rules

- **Terraform modules:** `apigee/terraform-modules` was archived January 5, 2026. Compose thin root HCL over pinned `GoogleCloudPlatform/cloud-foundation-fabric` (`v61.0.0`, see [examples/poc-quickstart/](../examples/poc-quickstart/)). Do not fork modules.
- **Feb 23, 2027 VPC-SC + PSC enforcement:** Applies bidirectionally to cross-project `instances.create/patch` (`consumer_accept_list`) and `endpointAttachments.create` (even when Apigee is non-peered) whenever either project is in a perimeter restricting `apigee.googleapis.com`.
- **Shared VPC `ACCEPT_MANUAL` ordering:** Allowlist Apigee's tenant `apigeeProjectId` (ending in `-tp`), point `google_apigee_dns_zone` to the host project, enable `--allow-global-access` on the producer forwarding rule **before** creating the endpoint attachment, and split production applies into 3 ordered steps (`01-host-base` -> `02-apigee` -> `03-host-ingress`) to break circular dependencies.
- **mTLS:** Cloud LB mTLS (`ServerTLSPolicy` + `TrustConfig`) rejects self-signed client certificates.
- **Static NAT IP sizing:** `S = ceil((150 + T) * B)`, `N = max(4096 * E, ceil((512 / 75) * R)) + 6144`, `I = ceil(max(S, N) / 64512)` (e.g., 1,000 TPS at 0.1s to one Azure IP requires `I = 3` static NAT IPs).
- **Timeout chain:** Cloud LB Backend Service `timeoutSec` defaults to **30s** (silently defeats raising Apigee `io.timeout.millis` from 55s to 300s). Always set `LB timeoutSec` > Apigee `api.timeout` / `io.timeout.millis`.

## Single-Hostname Strangler-Fig Cutover

DNS is path-blind and cached by resolvers; it cannot shift one API at a time on `api.company.com`. Prefer:

1. **Existing L7 edge router** (Azure Front Door, Cloudflare, Akamai, App Gateway): per-path weighted routing; preserve `Host`.
2. **Cloud XLB-in-front strangler:** Flip `api.company.com` once to Apigee's XLB; route migrated coarse path prefixes to the PSC NEG and default `/*` to APIM's `*.azure-api.net` (avoids double Apigee call billing on unmigrated APIs).
3. **APIM-in-front strangler:** Zero Day-1 DNS flip; forward migrated APIs via `<set-backend-service>` to Apigee and bypass duplicate APIM auth/quota policies.
4. **Split hostname:** New hostname for cooperating internal clients or planned major versions.

Co-locate GCP and Azure regions during transition and model **double egress** (Azure -> GCP -> client). For APIM self-hosted gateways or countries without an Apigee X runtime region, evaluate **Apigee Hybrid** (Enterprise / Enterprise Plus).

## Tenancy and Limits

- **Organizations cost `$0`** (1:1 with a GCP project). Fixed cost is driven by **`Environment x Region`** (PAYG at 730 hr/mo: `Base` `~$365/mo` [Standard only, no Shared Flows/Products, 50 QPS, 20 PDUs, max 5/org], `Intermediate` `~$1,460/mo` [100 QPS, 50 PDUs, max 5/org], `Comprehensive` `~$3,431/mo` [autoscaled, multi-region, 100 PDUs incl., up to 85/org]; Subscription 2024 Std/Ent/Ent Plus: 3/6/12 active envs/region, 250/500/1,500 PDUs).
- **Example (30 APIM instances: 10 BUs x 3 envs, 2-region prod, 730 hr/mo):** 1:1 env (40 units: 5 Base + 5 Int + 10 Comp nonprod + 20 Comp prod) is `~$112,055/mo` fixed (`+$15,330/mo` if Base envs need Shared Flows/Products), vs. consolidated `nonprod` + `prod` orgs with 4 units (2 Int + 2 Comp) at `~$9,782/mo` before calls and networking.
- **Default model (T4 + T3):** Separate `nonprod` and `prod` orgs, plus dedicated orgs only for hard stops (DRZ, VPC-SC, CMEK, strict B2B/M&A consumer isolation, project-level billing chargeback, analytics region, billing model, or hard caps). Use **Apigee Spaces** (max **20/org**, vs. 30 APIM Premium workspaces) for team RBAC on proxies, shared flows, API products, and proxy-scoped KVMs. Carve out dedicated environments (T2) when teams need conflicting Flow Hooks, isolated env KVMs, or separate SLA tiers.
- **Key limits:** 85 envs/org, 85 env groups, 100 hostnames/env group, 10 instances/org, 6,000 PDUs/instance, 150 Shared Flows/env (75 in PAYG docs), 10 ProxyEndpoints/proxy, 200 flows/proxy, 250 retained revisions/proxy, 10 keys/app, 1,000 PSC endpoint attachments/org, 10 integrated portals (none with DRZ).
