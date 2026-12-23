# Production Shared VPC Example (3-Step Apply)

This example provisions a non-VPC-peered Apigee X organization attached to a Shared VPC host project, a dedicated Apigee API hub host project, and northbound Private Service Connect (PSC) ingress (External HTTPS ALB with Cloud Armor and optional Internal HTTPS ALB).

## Why Three Ordered Applies?

Southbound `ACCEPT_MANUAL` PSC service attachments and private DNS peering create a circular dependency between the Shared VPC host project and the Apigee service project (Apigee creates a tenant project ID ending in `-tp` during org creation, and produces `7.0.x.y` private endpoint attachment IPs only after the producer service attachment exists).

```text
01-host-base/          -->  02-apigee/                     -->  03-host-ingress/
Shared VPC host,            Apigee X org (prevent_destroy),     External HTTPS ALB + Cloud Armor
PSC NEG subnet,             ext/int envgroups & envs,           (explicit host-rule allowlist),
proxy-only subnet,          Spaces, private DNS peering,        optional Internal HTTPS ALB
PSC NAT subnet              dedicated API hub + attachment
```

If you need southbound `ACCEPT_MANUAL` private backends (GCP or Azure/on-prem via Hybrid Connectivity NEG):

1. Apply `01-host-base/`.
2. Apply `02-apigee/` and note output `apigee_tenant_project_id` (ends in `-tp`).
3. Apply `03-host-ingress/` (and configure your producer Service Attachment allowlisting `apigee_tenant_project_id`, **not** the customer GCP project ID).
4. Pass the producer Service Attachment URI in `endpoint_attachments` and re-apply `02-apigee/`.

## Prerequisites & Guardrails

- Terraform `>= 1.12.2` with a remote GCS state bucket per step (uncomment `backend "gcs" {}` in each `versions.tf`). Keep landing-zone state separate from proxy CI/CD.
- **Irreversible choices:** `disable_vpc_peering`, `analytics_region`, `billing_type`, DRZ, and CMEK cannot be changed in place. `google_apigee_organization.this` sets `lifecycle { prevent_destroy = true }` because a paid org stays in 7-day soft-delete (`retention = "DELETION_RETENTION_UNSPECIFIED"` or `MINIMUM` 24h) on deletion.
- **VPC-SC note:** Non-peered Apigee X does not support placing the Apigee project itself inside a VPC-SC perimeter (VPC-SC on Apigee requires VPC peering). Starting **February 23, 2027**, bidirectional VPC-SC + PSC enforcement applies whenever *either* project in a cross-project PSC link restricts `apigee.googleapis.com`.
- **Timeout chain:** `backend_timeout_sec` defaults to `75` seconds (above Cloud LB's 30s default and Apigee's 55s default `io.timeout.millis`).
- **Existing landing zone:** If you already run a Shared VPC (such as CFF FAST), skip `01-host-base/` and pass your existing VPC and subnet outputs into `02-apigee/` and `03-host-ingress/`.

## Validate Before Applying

```bash
for step in 01-host-base 02-apigee 03-host-ingress; do
  terraform -chdir="$step" init -backend=false -input=false
  terraform -chdir="$step" validate
done
```
