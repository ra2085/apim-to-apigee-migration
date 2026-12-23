# Networking, Cutover, and Tenancy

**One Apigee X organization can serve all four traffic directions at once** (external-to-external, external-to-internal, internal-to-external, and internal-to-internal). You do not need a separate Apigee org for each APIM instance or for internal versus external APIs.

## Simple Traffic Architecture

Separate public and private exposure with distinct **Environment Groups** (distinct hostnames) and explicit host-rule allowlists on your external load balancer so internal hostnames cannot be reached from the internet.

```mermaid
flowchart LR
    EXT[External Caller] --> XLB[External HTTPS ALB<br/>+ Cloud Armor]
    INT[Internal Caller] --> ILB[Internal HTTPS ALB]
    XLB --> APG[Apigee X<br/>Private Service Connect]
    ILB --> APG
    APG --> PUB[Public Backend<br/>Direct or Static NAT IP]
    APG --> GCP[Private GCP Backend<br/>PSC + Internal LB]
    APG --> AZ[Azure / On-Prem Backend<br/>PSC + Hybrid NEG + VPN]
```

| Traffic Pattern | Northbound Entry | Southbound Target | Environment Group | Key Note |
| :--- | :--- | :--- | :--- | :--- |
| **External to External** | Global or Regional External ALB | Public egress or static NAT IP | `ext-*` | Add static NAT IPs if the backend uses IP allowlists. |
| **External to Internal** | External ALB + Cloud Armor | PSC to GCP or Hybrid NEG to Azure | `ext-*` | Enforce URL-map host allowlist on the external ALB. |
| **Internal to External** | Internal ALB (or direct PSC) | Public egress (or Cloud NAT under VPC-SC) | `int-*` | Use VPC-peered Apigee if VPC-SC protects the Apigee project. |
| **Internal to Internal** | Internal ALB (or direct PSC) | PSC to GCP or Hybrid NEG to Azure | `int-*` | Keep Hybrid NEG, LB, and VPN/Interconnect in the same region. |

- **Default core setup (non-peered):** Uses Private Service Connect (`disable_vpc_peering = true`) with no `/22` or `/28` CIDR reservations.
- **When you need VPC Service Controls:** Use a VPC-peered Apigee X org (`/22` plus `/28` per instance) and route internet egress (such as Entra ID JWKS lookups) through Cloud NAT or Secure Web Proxy.
- **Direct PSC callers:** Layer 4 only, with no WAF, mTLS termination, or URL map. Avoid it on environments that require those controls.

## Terraform Starters

Two starter configurations build on pinned `GoogleCloudPlatform/cloud-foundation-fabric` (`v61.0.0`) modules (no forked modules):

- **[POC Quickstart](https://github.com/ra2085/apim-to-apigee-migration/tree/main/examples/poc-quickstart):** Single-step non-peered Apigee X organization and Apigee API hub for evaluation.
- **[Production Shared VPC](https://github.com/ra2085/apim-to-apigee-migration/tree/main/examples/prod-shared-vpc):** Three ordered steps (`01-host-base`, `02-apigee`, `03-host-ingress`) separating Shared VPC subnets, Apigee X plus dedicated API hub, and load balancers with Cloud Armor.

You can also run the `apim-network-tf` skill (interactive Q&A or a `network-snapshot.yaml` file) to adapt the Terraform to your existing network.

### Key Networking Guardrails

- **Timeouts:** Cloud Load Balancing backend services default to **30 seconds**, while Apigee targets default to **55 seconds**. Set the load balancer timeout higher than Apigee's timeout (the production starter defaults to **75 seconds**).
- **VPC-SC and PSC enforcement (February 23, 2027):** Starting on that date, bidirectional VPC-SC checks apply to cross-project PSC connections whenever either project restricts `apigee.googleapis.com`, even for non-peered Apigee orgs.
- **Shared VPC private backends:** When using `ACCEPT_MANUAL` PSC attachments, allowlist Apigee's tenant project ID (`apigee_tenant_project_id`, ending in `-tp`), not your customer GCP project ID. Enable `--allow-global-access` on the producer forwarding rule before creating the endpoint attachment.
- **Client certificates (mTLS):** Cloud Load Balancing mTLS (`ServerTLSPolicy` and `TrustConfig`) rejects self-signed client certificates.
- **Azure/on-premises backends:** Connect PSC through a regional internal load balancer and Hybrid Connectivity NEG (`NON_GCP_PRIVATE_IP_PORT`) with Cloud Router global dynamic routing over HA VPN or Cross-Cloud Interconnect.

Static NAT IP sizing formulas are in [Technical Details](reference/technical-details.md).

## Gradual Cutover on One Hostname

DNS changes are cached and apply to an entire hostname, so DNS alone cannot move one API at a time on `api.company.com`. Pick one of these four patterns:

1. **Existing edge router (recommended when available):** Use Azure Front Door, Cloudflare, Akamai, or Application Gateway for per-path weighted routing while preserving the `Host` header.
2. **Cloud External LB in front:** Move `api.company.com` once to Apigee's external load balancer. Route migrated path prefixes to Apigee and send `/*` back to `*.azure-api.net` so unmigrated APIs are not double-billed in Apigee.
3. **APIM in front:** Skip the day-one DNS flip. Forward migrated APIs from APIM to Apigee and disable duplicate auth or quota policies in APIM.
4. **New hostname:** Use a separate hostname for cooperating internal clients or planned major API versions.

During transition, place Apigee and Azure APIM in nearby regions and account for cross-cloud egress (Azure to GCP to client). For APIM self-hosted gateways or countries without an Apigee X runtime region, evaluate **Apigee Hybrid** (Enterprise or Enterprise Plus).

## Tenancy and Limits

**Apigee organizations cost $0** (one per GCP project). Fixed cost comes from **Environment x Region**.

Consolidating APIM instances into shared Apigee organizations typically reduces fixed cost sharply compared to a 1:1 mapping:

- **Default setup:** One `nonprod` org and one `prod` org. Use **Apigee Spaces** (up to 20 per org, compared to 30 APIM Premium workspaces) for team RBAC over proxies, shared flows, API products, and proxy-scoped KVMs.
- **When to add an environment:** Conflicting Flow Hooks, isolated environment KVMs, or separate SLA tiers.
- **When to add an organization:** Hard boundaries such as Data Residency, VPC-SC, CMEK, strict B2B/M&A consumer isolation, project-level chargeback, analytics region, billing model, or org-wide quotas.

### Example Fixed-Cost Comparison

For 30 APIM instances (10 business units x 3 environments, 2-region production, 730 hours/month on Pay-as-you-go; confirm current pricing):

| Model | Environment Units | Estimated Fixed Monthly Cost |
| :--- | :--- | :--- |
| **1:1 per instance** | 40 (5 Base, 5 Intermediate, 10 Comp non-prod, 20 Comp prod) | ~$112,055/mo (+$15,330/mo if Base needs Shared Flows/Products) |
| **Consolidated (`nonprod` + `prod`)** | 4 (2 Intermediate, 2 Comprehensive) | ~$9,782/mo (before API calls and networking) |

PAYG reference rates (730 hr/mo): `Base` ~$365/mo (Standard only, no Shared Flows or Products, 50 QPS, 20 PDUs, max 5/org), `Intermediate` ~$1,460/mo (100 QPS, 50 PDUs, max 5/org), `Comprehensive` ~$3,431/mo (autoscaled, multi-region, 100 PDUs included, up to 85/org). Subscription 2024 tiers (Standard / Enterprise / Enterprise Plus) include 3 / 6 / 12 active environments per region and 250 / 500 / 1,500 deployed proxy units (PDUs).

### Key Platform Limits

| Resource | Limit |
| :--- | :--- |
| Environments / Environment groups per org | 85 / 85 |
| Hostnames per environment group | 100 |
| Runtime instances per org | 10 (6,000 PDUs per instance) |
| Apigee Spaces per org | 20 |
| Shared flows per environment | 150 (75 in PAYG docs) |
| Proxy endpoints / flows per proxy | 10 / 200 |
| Retained revisions per proxy | 250 |
| Keys per app | 10 |
| PSC endpoint attachments per org | 1,000 |
