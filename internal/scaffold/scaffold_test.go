// Copyright 2026 Google LLC
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package scaffold

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ra2085/apim-to-apigee-migration/internal/model"
)

func TestScaffoldFailsClosedOnInsecureCORS(t *testing.T) {
	inv := &model.Inventory{
		APIs: []model.API{{
			ID:     "orders",
			Path:   "orders",
			Policy: &model.PolicyDoc{XML: `<policies><inbound><cors allow-credentials="true"><allowed-origins><origin>*</origin></allowed-origins></cors></inbound></policies>`},
		}},
	}
	if _, err := Run(inv, nil, Options{OutDir: t.TempDir()}); err == nil {
		t.Fatal("expected error for CORS * + allow-credentials=true")
	}
}

func TestScaffoldGeneratesValidXMLAndEscapesBraces(t *testing.T) {
	out := t.TempDir()
	inv := &model.Inventory{
		APIs: []model.API{
			{
				ID:                   "orders",
				DisplayName:          "Orders",
				Path:                 "v1/orders",
				ServiceURL:           "https://orders.example.com",
				SubscriptionRequired: true,
				SourceSHA256:         "abc123",
				Policy: &model.PolicyDoc{XML: `<policies><inbound>
					<set-header name="X-Lit"><value>{not-a-template}</value></set-header>
					<ip-filter action="allow"/>
					<rewrite-uri template="/internal/orders"/>
				</inbound></policies>`},
			},
			{
				ID:     "plain",
				Path:   "v1/plain",
				Policy: &model.PolicyDoc{XML: `<policies><inbound><base/></inbound></policies>`},
			},
		},
	}
	res, err := Run(inv, nil, Options{OutDir: out})
	if err != nil {
		t.Fatalf("Run failed: %v", err)
	}
	if len(res.Proxies) != 2 {
		t.Fatalf("expected 2 proxies, got %d", len(res.Proxies))
	}
	manifest, _ := os.ReadFile(filepath.Join(out, "orders", "apiproxy", "orders.xml"))
	if !strings.Contains(string(manifest), "apim2apigee:source-sha256=abc123") {
		t.Fatalf("missing source-sha256 comment: %s", manifest)
	}
	hdrPol, _ := os.ReadFile(filepath.Join(out, "orders", "apiproxy", "policies", "AM-HeadersAndParams.xml"))
	if !strings.Contains(string(hdrPol), `\{not-a-template\}`) {
		t.Fatalf("expected escaped braces, got: %s", hdrPol)
	}
	proxyXML, _ := os.ReadFile(filepath.Join(out, "orders", "apiproxy", "proxies", "default.xml"))
	if !strings.Contains(string(proxyXML), "Cloud Armor") {
		t.Fatalf("expected Cloud Armor TODO for ip-filter")
	}
	// Plain API must NOT have target.copy.pathsuffix=false.
	if _, err := os.Stat(filepath.Join(out, "plain", "apiproxy", "policies", "AM-RewriteURI.xml")); err == nil {
		t.Fatal("plain proxy must not emit AM-RewriteURI")
	}
	zipData, err := ZipAPIProxy(filepath.Join(out, "orders"))
	if err != nil || len(zipData) == 0 {
		t.Fatalf("ZipAPIProxy failed: %v", err)
	}
}
