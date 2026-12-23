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

resource "google_compute_security_policy" "external" {
  count   = var.enable_cloud_armor ? 1 : 0
  project = var.host_project_id
  name    = "${var.name_prefix}-external-armor"
  type    = "CLOUD_ARMOR"

  rule {
    action   = "allow"
    priority = 2147483647
    match {
      versioned_expr = "SRC_IPS_V1"
      config {
        src_ip_ranges = ["*"]
      }
    }
    description = "Starter default rule; add explicit IP allowlists and WAF rules before production cutover."
  }
}

# Global External HTTPS ALB -> PSC NEG -> Apigee X.
# Explicit host_rules allowlist external_hostnames so unmatched or spoofed Host
# headers cannot reach internal Apigee environment groups.
module "external_alb" {
  source = "github.com/GoogleCloudPlatform/cloud-foundation-fabric//modules/net-lb-app-ext?ref=v61.0.0"

  project_id          = var.host_project_id
  name                = "${var.name_prefix}-ext-alb"
  use_classic_version = false
  protocol            = "HTTPS"

  ssl_certificates = {
    managed_configs = {
      default = {
        domains = var.external_hostnames
      }
    }
  }

  backend_service_configs = {
    default = {
      backends = [
        {
          group = "apigee-psc"
        }
      ]
      health_checks   = []
      protocol        = "HTTPS"
      timeout_sec     = var.backend_timeout_sec
      security_policy = var.enable_cloud_armor ? google_compute_security_policy.external[0].id : null
    }
  }

  health_check_configs = {}

  neg_configs = {
    apigee-psc = {
      psc = {
        region         = var.region
        target_service = var.apigee_service_attachment
        network        = var.host_network_self_link
        subnetwork     = var.psc_neg_subnet_self_link
      }
    }
  }

  urlmap_config = {
    default_url_redirect = {
      host          = var.external_hostnames[0]
      https         = true
      response_code = "FOUND"
      strip_query   = true
    }
    host_rules = [
      {
        hosts        = var.external_hostnames
        path_matcher = "external-apis"
        description  = "Allowlist only external Apigee environment group hostnames."
      }
    ]
    path_matchers = {
      external-apis = {
        default_service = "default"
      }
    }
  }
}

# Optional Regional Internal HTTPS ALB -> PSC NEG -> Apigee X (Leg 1B).
# Requires the regional proxy-only subnet created in 01-host-base and a self-managed cert.
module "internal_alb" {
  count  = var.enable_internal_lb ? 1 : 0
  source = "github.com/GoogleCloudPlatform/cloud-foundation-fabric//modules/net-lb-app-int?ref=v61.0.0"

  project_id    = var.host_project_id
  region        = var.region
  name          = "${var.name_prefix}-int-alb"
  protocol      = "HTTPS"
  global_access = var.internal_global_access

  ssl_certificates = {
    certificate_ids = var.internal_ssl_certificate_ids
  }

  vpc_config = {
    network    = var.host_network_self_link
    subnetwork = var.psc_neg_subnet_self_link
  }

  backend_service_configs = {
    default = {
      backends = [
        {
          group = "apigee-psc"
        }
      ]
      health_checks = []
      protocol      = "HTTPS"
      timeout_sec   = var.backend_timeout_sec
    }
  }

  health_check_configs = {}

  neg_configs = {
    apigee-psc = {
      psc = {
        region         = var.region
        target_service = var.apigee_service_attachment
        network        = var.host_network_self_link
        subnetwork     = var.psc_neg_subnet_self_link
      }
    }
  }
}
