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

module "host_vpc" {
  source = "github.com/GoogleCloudPlatform/cloud-foundation-fabric//modules/net-vpc?ref=v61.0.0"

  project_id                  = var.host_project_id
  name                        = var.network_name
  shared_vpc_host             = true
  shared_vpc_service_projects = distinct(concat([var.apigee_project_id], var.extra_service_project_ids))

  subnets = [
    {
      name          = "apigee-psc-neg-${var.region}"
      region        = var.region
      ip_cidr_range = var.psc_neg_subnet_cidr
      description   = "Northbound PSC NEG and internal LB forwarding rule subnet."
    }
  ]

  subnets_proxy_only = [
    {
      name          = "proxy-only-${var.region}"
      region        = var.region
      ip_cidr_range = var.proxy_only_subnet_cidr
      description   = "Regional proxy-only subnet for Application Load Balancers."
    }
  ]

  subnets_psc = [
    {
      name          = "psc-nat-${var.region}"
      region        = var.region
      ip_cidr_range = var.psc_nat_subnet_cidr
      description   = "PSC NAT subnet for southbound producer Service Attachments."
    }
  ]
}
