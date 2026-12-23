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

output "external_alb_addresses" {
  description = "External HTTPS ALB forwarding rule IP addresses (point external DNS A records here)."
  value       = module.external_alb.address
}

output "internal_alb_address" {
  description = "Internal HTTPS ALB IP address (null when enable_internal_lb = false)."
  value       = var.enable_internal_lb ? module.internal_alb[0].address : null
}

output "cloud_armor_policy_id" {
  description = "Starter Cloud Armor security policy ID (null when enable_cloud_armor = false)."
  value       = var.enable_cloud_armor ? google_compute_security_policy.external[0].id : null
}
