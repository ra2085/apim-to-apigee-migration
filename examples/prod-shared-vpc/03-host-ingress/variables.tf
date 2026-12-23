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

variable "host_project_id" {
  description = "Shared VPC host project ID hosting the load balancers and PSC NEGs."
  type        = string
}

variable "region" {
  description = "Region of the Apigee X instance and PSC NEG subnet."
  type        = string
  default     = "us-central1"
}

variable "name_prefix" {
  description = "Resource name prefix for load balancers and Cloud Armor policies."
  type        = string
  default     = "apigee-prod"
}

variable "host_network_self_link" {
  description = "Shared VPC network self link (from 01-host-base output network_self_link)."
  type        = string
}

variable "psc_neg_subnet_self_link" {
  description = "Subnet self link for northbound PSC NEGs and ILB forwarding rules (from 01-host-base)."
  type        = string
}

variable "apigee_service_attachment" {
  description = "Apigee instance northbound PSC service attachment URI (from 02-apigee output apigee_service_attachments[region])."
  type        = string
}

variable "external_hostnames" {
  description = "Allowlisted external hostnames routed to the Apigee ext-prod environment group (prevents Host-header spoofing to internal envgroups)."
  type        = list(string)
  validation {
    condition     = length(var.external_hostnames) > 0
    error_message = "external_hostnames must contain at least one hostname."
  }
}

variable "backend_timeout_sec" {
  description = "Cloud LB backend service timeout in seconds (keep above Apigee default io.timeout.millis of 55s; Cloud LB defaults to 30s)."
  type        = number
  default     = 75
}

variable "enable_cloud_armor" {
  description = "Attach a starter Google Cloud Armor security policy to the external backend service (replace default allow rule with allow/deny and WAF rules before cutover)."
  type        = bool
  default     = true
}

variable "enable_internal_lb" {
  description = "Provision an optional Regional Internal HTTPS Application Load Balancer for internal consumers (requires a self-managed regional SSL certificate)."
  type        = bool
  default     = false
}

variable "internal_ssl_certificate_ids" {
  description = "Regional self-managed SSL certificate IDs for the internal HTTPS ALB (required when enable_internal_lb = true)."
  type        = list(string)
  default     = []
}

variable "internal_global_access" {
  description = "Enable global access on the internal HTTPS ALB forwarding rule."
  type        = bool
  default     = false
}
