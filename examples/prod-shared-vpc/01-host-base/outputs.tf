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

output "host_project_id" {
  description = "Shared VPC host project ID."
  value       = var.host_project_id
}

output "network_id" {
  description = "Shared VPC network resource ID (pass into 02-apigee for private DNS peering)."
  value       = module.host_vpc.id
}

output "network_self_link" {
  description = "Shared VPC network self link (pass into 03-host-ingress)."
  value       = module.host_vpc.self_link
}

output "subnet_self_links" {
  description = "Regular subnet self links keyed by region/name."
  value       = module.host_vpc.subnet_self_links
}

output "psc_nat_subnet_self_links" {
  description = "PSC NAT subnet self links keyed by region/name."
  value       = { for k, v in module.host_vpc.subnets_psc : k => v.self_link }
}
