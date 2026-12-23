---
name: apim-network-tf
description: Guides users through designing Apigee X and API hub networking across internal/external traffic quadrants, Shared VPC, peering vs. Private Service Connect, and VPC-SC, then composes thin Terraform over pinned cloud-foundation-fabric modules. Supports guided Q&A and abstracted network-snapshot.yaml input. Use when provisioning Apigee X infrastructure for a POC or Azure APIM migration.
---

# Apigee X & API hub Network and Terraform Builder

Use the **3-leg composable model** so one Apigee X organization can serve all four traffic quadrants (`External -> External`, `External -> Internal`, `Internal -> External`, `Internal -> Internal`) using separate Environment Groups and explicit External Load Balancer host-rule allowlists.

## Step 1: Collect Requirements (Two Supported Modes)

Do **not** ask users to paste raw, unredacted cloud dumps, real private CIDRs, hostnames, project IDs, tenant IDs, or credentials into an agent session.

### Mode 1: Guided 7-Question Q&A

Skip any question the user already answered. Show the default in brackets.

1. **Mode:** POC or Production? `[POC]`
2. **Active traffic quadrants:** Which apply among External->External, External->Internal, Internal->External, Internal->Internal, and are internal backends in GCP, Azure/on-prem, or both? `[External->External]`
3. **Existing network:** Standalone VPC, Shared VPC, or an existing enterprise landing zone (such as CFF FAST)? `[Standalone]`
4. **Compliance:** Is VPC Service Controls (VPC-SC) required on the Apigee project **or any peer project** (Shared VPC host or southbound producer), is Data Residency (DRZ) enabled, or is strict CMEK-only required? `[None]`
5. **Cross-cloud connectivity:** Does an HA VPN or Cross-Cloud Interconnect to Azure/on-prem already exist, in which region, and is Cloud Router global dynamic routing enabled? `[No]`
6. **Edge & egress extras:** Static outbound NAT IPs (for Azure IP allowlisting), northbound client mTLS, or southbound mTLS / self-signed certs? `[None]`
7. **Billing, regions, and API hub:** `EVALUATION`, `PAYG`, or `SUBSCRIPTION`; region(s); and dedicated API hub host project vs. co-located? `[EVALUATION for POC / PAYG for prod, us-central1, dedicated host project if bridging to prod]`

### Mode 2: Abstracted `network-snapshot.yaml`

Accept a sanitized YAML file containing **booleans, enums, counts, and region names only** (see [references/network-snapshot.example.yaml](references/network-snapshot.example.yaml)).

- If the user pastes real IPs, CIDR ranges, project IDs, subscription/tenant IDs, or hostnames, **stop** and ask them to replace them with placeholders before proceeding.
- Keep any raw `gcloud` or `az` network discovery commands strictly manual (outside the automated agent path); the user fills in the abstracted YAML from their own terminal output.
- Ask follow-up questions only for fields left `unknown` or omitted that change the topology choice.

## Step 2: Apply Hard-Stop Rules

- **VPC-SC on Apigee project:** Use **VPC-peered** Apigee X (non-peered Apigee X does not support VPC-SC). Size the PSA range for `/22` + `/28` per instance (`/20` to `/16` for multiple envs/shared PSA), set Exchange subnet routes with public IP to `None`, and plan explicit outbound egress (Cloud NAT / Secure Web Proxy) for Entra ID JWKS fetches because VPC-SC blocks public internet egress.
- **No VPC-SC on Apigee project:** Default to **non-VPC-peered** (`disable_vpc_peering = true`, zero CIDR ranges).
- **VPC-SC on any peer project (effective Feb 23, 2027):** Applies bidirectionally to cross-project `instances.create/patch` (`consumer_accept_list`) and `endpointAttachments.create`, even when Apigee is non-peered. Require same perimeter, valid bridge, or an egress rule in every restricting perimeter to the peer project.
- **Existing landing zone (`existing_landing_zone != none`):** Never generate a competing VPC or VPN. Emit a small integration snippet consuming existing VPC/subnet/router outputs plus ticket-ready `iam-prerequisites.md`.
- **Shared VPC:** On `ACCEPT_MANUAL` southbound Service Attachments, allowlist Apigee's tenant `apigeeProjectId` (ending in `-tp`), not the customer project ID. Point `google_apigee_dns_zone` to the host project with `roles/dns.peer` on the Apigee service agent. Split production applies into 3 ordered steps (`01-host-base` -> `02-apigee` -> `03-host-ingress`) to avoid circular dependencies.
- **Hybrid Connectivity NEG (Azure/on-prem private backends):** Require Cloud Router global dynamic routing, keep LB + Hybrid NEG + VPN/Interconnect in the same region, enable `--allow-global-access` on the producer forwarding rule **before** creating the Apigee endpoint attachment, and advertise the proxy-only subnet CIDR to Azure/on-prem.
- **API hub (always on):** CFF has no API hub module; use raw `hashicorp/google` resources. Set `depends_on` on the Apigee org/module when co-located. Use one API hub host project **per VPC-SC perimeter**. Set `disable_search = true` (omit `vertex_location`) for strict CMEK-only. Note that API hub plugin instances are unsupported when DRZ is enabled on the Apigee org.
- **mTLS:** Cloud LB mTLS rejects self-signed client certificates. Block Direct PSC (L4) on mTLS environments, and configure custom client-cert headers on every Backend Service targeting the Apigee PSC NEG.
- **Timeout chain:** Set Cloud LB Backend Service `timeoutSec` (default 30s) above Apigee `io.timeout.millis` (default 55s vs. APIM 300s).

## Step 3: Generate Thin Root Terraform

- Start from the matching CI-validated example (pinned to `GoogleCloudPlatform/cloud-foundation-fabric` `v61.0.0`):
  - POC / standalone: [examples/poc-quickstart/](../../../examples/poc-quickstart/)
  - Production Shared VPC (3-step apply): [examples/prod-shared-vpc/](../../../examples/prod-shared-vpc/)
- For optional legs (VPC-peered VPC-SC, regional DRZ external ALB, southbound PSC producer / Hybrid NEG, extra NAT IPs), compose from [references/cff-v61-snippets.md](references/cff-v61-snippets.md). Do **not** fork or author custom Terraform modules.
- On `PAYG`, explicitly set `type = "INTERMEDIATE"` (or `"COMPREHENSIVE"`); `BASE` supports Standard proxies only.
- In Production mode, include remote GCS backend config (`backend "gcs" {}`) and place `lifecycle { prevent_destroy = true }` directly on `google_apigee_organization` (Terraform does not support `prevent_destroy` directly on `module` blocks).
- Always present: (1) a Mermaid or ASCII diagram of the active quadrants, (2) a plain-English rationale, (3) an **Immutability & Ordering Checklist** (noting `ForceNew` on a paid org fails mid-apply due to 7-day soft-delete), and (4) `iam-prerequisites.md`.

## Step 4: Validate and Stop

- Run `terraform fmt -check -recursive`, and if network access is available, `terraform init -backend=false` and `terraform validate` on each step directory.
- If running offline, note that `terraform init -backend=false` still downloads providers/modules, and that `terraform fmt` alone does not verify module input names; print the `init` and `validate` commands for the user to run.
- **Never run `terraform apply`.**
