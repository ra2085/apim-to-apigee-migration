# Copyright 2026 Google LLC
#
# Licensed under the Apache License, Version 2.0 (the "License");
# you may not use this file except in compliance with the License.
# You may obtain a copy of the License at
#
#     http://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing, software
# distributed under the License is distributed on an "AS IS" BASIS,
# WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
# See the License for the specific language governing permissions and
# limitations under the License.

locals {
  is_colocated = var.apihub_project_id == var.project_id
}

resource "google_project_service" "apigee_api" {
  project            = var.project_id
  service            = "apigee.googleapis.com"
  disable_on_destroy = false
}

resource "google_project_service" "apihub_api" {
  project            = var.apihub_project_id
  service            = "apihub.googleapis.com"
  disable_on_destroy = false
}

# Non-VPC-peered Apigee X organization (disable_vpc_peering = true).
# No /22 or /28 VPC peering CIDR ranges are required.
# Note: VPC Service Controls requires VPC peering; see docs/networking-and-tenancy.md.
module "apigee" {
  source = "github.com/GoogleCloudPlatform/cloud-foundation-fabric//modules/apigee?ref=v61.0.0"

  project_id = var.project_id
  organization = {
    analytics_region    = var.region
    billing_type        = var.billing_type
    disable_vpc_peering = true
    runtime_type        = "CLOUD"
  }
  envgroups = {
    (var.envgroup_name) = var.hostnames
  }
  environments = {
    (var.environment_name) = {
      description = "POC migration environment"
      envgroups   = [var.envgroup_name]
      # Explicitly select INTERMEDIATE on PAYG so Extensible proxies, Shared Flows,
      # and API Products are supported (Base allows Standard proxies only).
      type = var.billing_type == "PAYG" ? "INTERMEDIATE" : null
    }
  }
  instances = {
    (var.region) = {
      consumer_accept_list = length(var.consumer_accept_list) > 0 ? var.consumer_accept_list : null
      environments         = [var.environment_name]
      name                 = "poc-${var.region}"
    }
  }

  depends_on = [google_project_service.apigee_api]
}

# Always-on Apigee API hub (core service is free).
# When co-located with Apigee, depends_on = [module.apigee] prevents API hub
# from auto-creating a default Apigee organization before module.apigee runs.
resource "google_project_service_identity" "apihub" {
  provider = google-beta
  project  = var.apihub_project_id
  service  = "apihub.googleapis.com"

  depends_on = [google_project_service.apihub_api]
}

resource "google_project_iam_member" "apihub_roles" {
  for_each = toset([
    "roles/apihub.admin",
    "roles/apihub.runtimeProjectServiceAgent",
  ])
  project = var.apihub_project_id
  role    = each.key
  member  = "serviceAccount:${google_project_service_identity.apihub.email}"
}

resource "google_apihub_host_project_registration" "this" {
  project                      = var.apihub_project_id
  location                     = var.region
  host_project_registration_id = var.apihub_project_id
  gcp_project                  = "projects/${var.apihub_project_id}"

  depends_on = [
    module.apigee,
    google_project_service.apihub_api,
  ]
}

resource "google_apihub_api_hub_instance" "this" {
  project             = var.apihub_project_id
  location            = var.region
  api_hub_instance_id = var.apihub_instance_id
  description         = "API hub catalog for Azure APIM migration"

  config {
    disable_search = var.disable_apihub_search
  }

  depends_on = [
    google_apihub_host_project_registration.this,
    google_project_iam_member.apihub_roles,
  ]
}

resource "google_apihub_runtime_project_attachment" "apigee" {
  count                         = local.is_colocated ? 0 : 1
  project                       = var.apihub_project_id
  location                      = var.region
  runtime_project_attachment_id = var.project_id
  gcp_project                   = "projects/${var.project_id}"

  depends_on = [
    module.apigee,
    google_apihub_api_hub_instance.this,
  ]
}
