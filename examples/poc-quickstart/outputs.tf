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
  description = "Apigee organization ID."
  value       = module.apigee.org_id
}

output "apigee_service_attachments" {
  description = "Northbound PSC service attachment URIs keyed by region."
  value       = module.apigee.service_attachments
}

output "apihub_instance_name" {
  description = "Provisioned API hub instance resource name."
  value       = google_apihub_api_hub_instance.this.name
}
