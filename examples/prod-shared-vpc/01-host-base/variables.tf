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
  description = "Shared VPC host GCP project ID."
  type        = string
}

variable "apigee_project_id" {
  description = "Apigee X organization GCP project ID registered as a Shared VPC service project."
  type        = string
}

variable "extra_service_project_ids" {
  description = "Optional additional Shared VPC service project IDs."
  type        = list(string)
  default     = []
}

variable "region" {
  description = "Primary GCP region for Shared VPC subnets."
  type        = string
  default     = "us-central1"
}

variable "network_name" {
  description = "Shared VPC network name."
  type        = string
  default     = "apigee-shared-vpc"
}

variable "psc_neg_subnet_cidr" {
  description = "CIDR range for the subnet hosting northbound PSC NEGs and ILB forwarding rules."
  type        = string
  default     = "10.20.0.0/24"
}

variable "proxy_only_subnet_cidr" {
  description = "CIDR range for the regional proxy-only subnet required by Internal/Regional Application Load Balancers (only one active per VPC/region)."
  type        = string
  default     = "10.20.1.0/24"
}

variable "psc_nat_subnet_cidr" {
  description = "CIDR range for the PSC producer NAT subnet (used by optional southbound Service Attachments)."
  type        = string
  default     = "10.20.2.0/24"
}
