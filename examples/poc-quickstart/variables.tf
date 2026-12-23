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

variable "project_id" {
  description = "Google Cloud project ID for the Apigee X organization (1:1)."
  type        = string
}

variable "apihub_project_id" {
  description = "Google Cloud project ID hosting Apigee API hub. Use a dedicated project when bridging a POC to production (same VPC-SC perimeter); set equal to project_id only for a throwaway single-project demo."
  type        = string
}

variable "region" {
  description = "Region for the Apigee X runtime instance, analytics, and API hub host registration."
  type        = string
  default     = "us-central1"
}

variable "billing_type" {
  description = "Apigee billing type: EVALUATION (60-day sandbox, cannot upgrade in place) or PAYG (explicit INTERMEDIATE environment; 7-day soft-delete default on org deletion)."
  type        = string
  default     = "EVALUATION"
  validation {
    condition     = contains(["EVALUATION", "PAYG"], var.billing_type)
    error_message = "billing_type must be EVALUATION or PAYG for the POC quickstart."
  }
}

variable "environment_name" {
  description = "Name of the initial Apigee environment."
  type        = string
  default     = "poc"
}

variable "envgroup_name" {
  description = "Name of the initial Apigee environment group."
  type        = string
  default     = "poc-group"
}

variable "hostnames" {
  description = "Hostnames assigned to the environment group (no wildcards)."
  type        = list(string)
}

variable "consumer_accept_list" {
  description = "Optional extra GCP project IDs permitted to create northbound PSC NEGs to this instance. Note: starting Feb 23, 2027, cross-project PSC requires bidirectional VPC-SC egress rules if either project is in a perimeter."
  type        = list(string)
  default     = []
}

variable "apihub_instance_id" {
  description = "Identifier for the API hub instance."
  type        = string
  default     = "default-hub"
}

variable "disable_apihub_search" {
  description = "Set true to disable API hub semantic search (required for strict CMEK-only deployments, as semantic search uses Google-managed encryption keys)."
  type        = bool
  default     = false
}
