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
  is_colocated = var.apihub_project_id == var.apigee_project_id
  envgroups = merge(
    {
      "ext-prod" = var.external_hostnames
    },
    length(var.internal_hostnames) > 0 ? {
      "int-prod" = var.internal_hostnames
    } : {}
  )
}

data "google_project" "apigee" {
  project_id = var.apigee_project_id
}

resource "google_project_service" "apigee_api" {
  project            = var.apigee_project_id
  service            = "apigee.googleapis.com"
  disable_on_destroy = false
}

resource "google_project_service" "apihub_api" {
  project            = var.apihub_project_id
  service            = "apihub.googleapis.com"
  disable_on_destroy = false
}

# Managed as a direct resource so lifecycle.prevent_destroy protects the paid org
# (Terraform does not support prevent_destroy directly on module blocks).
resource "google_apigee_organization" "this" {
  project_id                            = var.apigee_project_id
  analytics_region                      = var.region
  billing_type                          = var.billing_type
  disable_vpc_peering                   = true
  runtime_type                          = "CLOUD"
  retention                             = var.retention
  runtime_database_encryption_key_name  = var.database_encryption_key_name
  control_plane_encryption_key_name     = var.control_plane_encryption_key_name
  api_consumer_data_location            = var.api_consumer_data_location
  api_consumer_data_encryption_key_name = var.api_consumer_data_encryption_key_name

  lifecycle {
    prevent_destroy = true
  }

  depends_on = [google_project_service.apigee_api]
}

module "apigee" {
  source = "github.com/GoogleCloudPlatform/cloud-foundation-fabric//modules/apigee?ref=v61.0.0"

  project_id   = var.apigee_project_id
  organization = null
  envgroups    = local.envgroups

  environments = {
    prod = {
      description = "Production Apigee environment"
      envgroups   = keys(local.envgroups)
      type        = var.environment_type
    }
  }

  instances = {
    (var.region) = {
      name                 = "prod-${var.region}"
      environments         = ["prod"]
      consumer_accept_list = distinct(concat([var.host_project_id], var.extra_consumer_projects))
      enable_nat           = var.enable_nat
      activate_nat         = var.enable_nat
    }
  }

  endpoint_attachments = var.endpoint_attachments

  depends_on = [google_apigee_organization.this]
}

resource "google_apigee_space" "this" {
  for_each     = var.spaces
  org_id       = google_apigee_organization.this.id
  space_id     = each.key
  display_name = each.value
}

# Raw DNS peering zone (avoids CFF dns_zones referencing organization[0] when organization = null).
resource "google_project_iam_member" "apigee_dns_peer" {
  count   = length(var.dns_peering_zones) > 0 ? 1 : 0
  project = var.host_project_id
  role    = "roles/dns.peer"
  member  = "serviceAccount:service-${data.google_project.apigee.number}@gcp-sa-apigee.iam.gserviceaccount.com"

  depends_on = [google_project_service.apigee_api]
}

resource "google_apigee_dns_zone" "this" {
  for_each    = var.dns_peering_zones
  org_id      = google_apigee_organization.this.id
  dns_zone_id = each.key
  domain      = each.value.domain
  description = each.value.description

  peering_config {
    target_project_id = var.host_project_id
    target_network_id = var.host_network_id
  }

  depends_on = [google_project_iam_member.apigee_dns_peer]
}

# Dedicated Apigee API hub host project (core service is free).
# For strict CMEK-only, add cmek_settings inside config and set disable_apihub_search = true.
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
    google_apigee_organization.this,
    google_project_service.apihub_api,
  ]
}

resource "google_apihub_api_hub_instance" "this" {
  project             = var.apihub_project_id
  location            = var.region
  api_hub_instance_id = var.apihub_instance_id
  description         = "Production API hub catalog for Azure APIM migration"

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
  runtime_project_attachment_id = var.apigee_project_id
  runtime_project               = "projects/${var.apigee_project_id}"

  depends_on = [
    module.apigee,
    google_apihub_api_hub_instance.this,
  ]
}
