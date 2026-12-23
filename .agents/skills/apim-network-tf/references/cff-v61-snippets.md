# Pinned CFF `v61.0.0` Leg Reference Snippets

Use these fragments when extending [examples/poc-quickstart/](../../../../examples/poc-quickstart/) or [examples/prod-shared-vpc/](../../../../examples/prod-shared-vpc/) for optional legs. Bump refs quarterly alongside the validated examples, and always run `terraform init -backend=false && terraform validate` after composing.

## Leg 2B: VPC-Peered Apigee X (Required Only When VPC-SC Covers the Apigee Project)

Set `disable_vpc_peering = false` and pass `authorized_network` (mutually exclusive with `disable_vpc_peering = true`). Reserve a PSA range sized for `/22` + `/28` per instance (`/20` to `/16` when sharing PSA across environments):

```hcl
resource "google_apigee_organization" "this" {
  project_id          = var.apigee_project_id
  analytics_region    = var.region
  billing_type        = var.billing_type
  disable_vpc_peering = false
  authorized_network  = var.host_network_id
  runtime_type        = "CLOUD"

  lifecycle {
    prevent_destroy = true
  }
}
```

Reminder: configure explicit outbound egress (`Cloud NAT` or `net-swp`) for Entra ID JWKS fetches because VPC-SC blocks public internet egress, and set Exchange subnet routes with public IP to `None`.

## Leg 1A (DRZ): Regional External HTTPS ALB

For Data Residency (DRZ), use the regional external ALB module with a **self-managed** regional SSL certificate:

```hcl
module "external_alb_regional" {
  source = "github.com/GoogleCloudPlatform/cloud-foundation-fabric//modules/net-lb-app-ext-regional?ref=v61.0.0"

  project_id = var.host_project_id
  region     = var.region
  name       = "${var.name_prefix}-ext-reg-alb"
  protocol   = "HTTPS"
  # Supply self-managed regional SSL certificate IDs and explicit host_rules allowlist.
}
```

## Leg 3A: More Than One Static Outbound NAT IP

`modules/apigee` `enable_nat` / `activate_nat` provisions at most one NAT IP per instance. Add raw `google_apigee_nat_address` resources for additional IPs:

```hcl
resource "google_apigee_nat_address" "extra" {
  for_each    = toset(var.extra_nat_address_names)
  name        = each.key
  instance_id = module.apigee.instances[var.region].id
  activate    = true
}
```

## Leg 3B / 3C: Southbound Producer ILB + `ACCEPT_MANUAL` PSC Service Attachment

Allowlist `apigee_tenant_project_id` (ending in `-tp` from `02-apigee` output), **not** the customer GCP project ID. For Azure/on-prem private backends, attach a `NON_GCP_PRIVATE_IP_PORT` Hybrid Connectivity NEG, enable Cloud Router global dynamic routing, keep LB + Hybrid NEG + VPN/Interconnect in the same region, set `global_access = true` before creating the `EndpointAttachment`, and advertise the proxy-only subnet CIDR to Azure/on-prem.

```hcl
module "sb_producer_ilb" {
  source = "github.com/GoogleCloudPlatform/cloud-foundation-fabric//modules/net-lb-app-int?ref=v61.0.0"

  project_id    = var.host_project_id
  region        = var.region
  name          = "${var.name_prefix}-sb-producer"
  protocol      = "HTTPS"
  global_access = true

  vpc_config = {
    network    = var.host_network_self_link
    subnetwork = var.psc_neg_subnet_self_link
  }

  service_attachment = {
    nat_subnets          = [var.psc_nat_subnet_self_link]
    automatic_connection = false
    consumer_accept_lists = {
      (var.apigee_tenant_project_id) = 10
    }
  }
  # Configure backend_service_configs + neg_configs (hybrid or zonal/serverless) for your backends.
}
```

For southbound mTLS / TLS passthrough, swap `net-lb-app-int` for `net-lb-proxy-int?ref=v61.0.0`.
