# POC Quickstart Terraform Example

Provisions a non-VPC-peered Apigee X organization (using Private Service Connect, no `/22` or `/28` CIDR ranges) alongside Apigee API hub by composing pinned `GoogleCloudPlatform/cloud-foundation-fabric//modules/apigee` (`v61.0.0`) and `hashicorp/google` API hub resources.

## Before You Apply (Irreversible Settings)

- `billing_type`: `EVALUATION` runs for 60 days, cannot be upgraded in place to a paid org, does not support CMEK or Data Residency, and deletes immediately when destroyed. `PAYG` deploys an `INTERMEDIATE` environment (50 deployed proxy units, up to 100 QPS, Extensible proxies, Shared Flows, and API Products) and can upgrade in place to `Comprehensive` or switch to Subscription via Google Cloud sales. Paid org deletion uses a 7-day soft-delete retention window by default (`MINIMUM` is 24 hours).
- `disable_vpc_peering = true`: mutable only when zero runtime instances exist. If you require VPC Service Controls on the Apigee project, use a VPC-peered org instead (see [networking-and-tenancy.md](../../docs/networking-and-tenancy.md)).
- `apihub_project_id`: use a **dedicated** host project when bridging a POC to production (keep one API hub host project per VPC-SC perimeter). Deprovisioning API hub imposes a 7-day wait before reprovisioning in the same project.
- `region`: `analytics_region` and API hub host location are immutable.
- Keep this infrastructure Terraform state separate from API proxy and product CI/CD.

## Usage

```bash
cp terraform.tfvars.example terraform.tfvars
# Edit terraform.tfvars with your project IDs and hostname
terraform init
terraform plan
terraform apply
```

This example provisions the Apigee X core and API hub. Connect northbound traffic by attaching a PSC NEG from your Global External, Regional External, or Internal Application Load Balancer to the `apigee_service_attachments` output (or run the `apim-network-tf` skill for guided composition).
