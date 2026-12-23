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

variable "apigee_project_id" {
  description = "GCP project ID for the Apigee X organization (1:1)."
  type        = string
}

variable "apihub_project_id" {
  description = "Dedicated GCP project ID hosting Apigee API hub (scope one per VPC-SC perimeter)."
  type        = string
}

variable "host_project_id" {
  description = "Shared VPC host project ID owning northbound PSC NEGs and private DNS."
  type        = string
}

variable "host_network_id" {
  description = "Shared VPC network resource ID (from 01-host-base output network_id). Required when dns_peering_zones is non-empty."
  type        = string
  default     = null
}

variable "region" {
  description = "Primary GCP region for the Apigee X runtime instance, analytics, and API hub host registration."
  type        = string
  default     = "us-central1"
}

variable "billing_type" {
  description = "Paid Apigee billing type: PAYG or SUBSCRIPTION (immutable after org creation)."
  type        = string
  default     = "PAYG"
  validation {
    condition     = contains(["PAYG", "SUBSCRIPTION"], var.billing_type)
    error_message = "billing_type must be PAYG or SUBSCRIPTION for the production example."
  }
}

variable "environment_type" {
  description = "Apigee environment type: INTERMEDIATE or COMPREHENSIVE (BASE supports Standard proxies only)."
  type        = string
  default     = "COMPREHENSIVE"
  validation {
    condition     = contains(["INTERMEDIATE", "COMPREHENSIVE"], var.environment_type)
    error_message = "environment_type must be INTERMEDIATE or COMPREHENSIVE."
  }
}

variable "retention" {
  description = "Deletion retention for the paid Apigee org: DELETION_RETENTION_UNSPECIFIED (7 days default), MINIMUM (24h), or NO_RETENTION."
  type        = string
  default     = "DELETION_RETENTION_UNSPECIFIED"
}

variable "external_hostnames" {
  description = "Hostnames assigned to the ext-prod environment group (no wildcards)."
  type        = list(string)
}

variable "internal_hostnames" {
  description = "Optional hostnames assigned to the int-prod environment group (empty list skips int-prod)."
  type        = list(string)
  default     = []
}

variable "extra_consumer_projects" {
  description = "Optional additional GCP project IDs permitted to create northbound PSC NEGs."
  type        = list(string)
  default     = []
}

variable "enable_nat" {
  description = "Provision and activate one static Apigee outbound NAT IP per instance (add raw google_apigee_nat_address for more than one)."
  type        = bool
  default     = false
}

variable "endpoint_attachments" {
  description = "Optional southbound PSC endpoint attachments keyed by attachment ID (populate after Step 3 producer Service Attachment allowlists apigee_tenant_project_id)."
  type = map(object({
    region             = string
    service_attachment = string
  }))
  default = {}
}

variable "dns_peering_zones" {
  description = "Optional Apigee private DNS peering zones targeting the Shared VPC host network (requires host_network_id)."
  type = map(object({
    domain      = string
    description = string
  }))
  default = {}
}

variable "spaces" {
  description = "Optional Apigee Spaces keyed by space_id -> display_name (limit 20 Spaces per org)."
  type        = map(string)
  default     = {}
}

variable "apihub_instance_id" {
  description = "Identifier for the dedicated API hub instance."
  type        = string
  default     = "prod-hub"
}

variable "disable_apihub_search" {
  description = "Set true to disable API hub semantic search (required for strict CMEK-only deployments)."
  type        = bool
  default     = false
}

variable "database_encryption_key_name" {
  description = "Optional Cloud KMS key resource name for Apigee runtime database encryption (immutable)."
  type        = string
  default     = null
}

variable "control_plane_encryption_key_name" {
  description = "Optional Cloud KMS key resource name for Apigee control plane encryption (DRZ)."
  type        = string
  default     = null
}

variable "api_consumer_data_location" {
  description = "Optional DRZ control-plane region for API consumer data (immutable; note API hub plugin instances are unsupported under DRZ)."
  type        = string
  default     = null
}

variable "api_consumer_data_encryption_key_name" {
  description = "Optional Cloud KMS key resource name for API consumer data encryption (DRZ)."
  type        = string
  default     = null
}
