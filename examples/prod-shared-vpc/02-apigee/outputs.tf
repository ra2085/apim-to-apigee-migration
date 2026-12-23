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

output "apigee_org_id" {
  description = "Apigee organization resource ID."
  value       = google_apigee_organization.this.id
}

output "apigee_tenant_project_id" {
  description = "Apigee-managed tenant project ID (ends in -tp). Allowlist this ID on southbound ACCEPT_MANUAL PSC Service Attachments, not the customer project ID."
  value       = google_apigee_organization.this.apigee_project_id
}

output "apigee_service_attachments" {
  description = "Northbound PSC service attachment URIs keyed by region (pass into 03-host-ingress)."
  value       = module.apigee.service_attachments
}

output "endpoint_attachment_hosts" {
  description = "Southbound PSC endpoint attachment private IP addresses (7.0.x.y) keyed by attachment ID."
  value       = module.apigee.endpoint_attachment_hosts
}

output "apigee_nat_ips" {
  description = "Static outbound Apigee NAT IP addresses (when enable_nat = true)."
  value       = module.apigee.nat_ips
}

output "apihub_instance_name" {
  description = "Provisioned API hub instance resource name."
  value       = google_apihub_api_hub_instance.this.name
}
