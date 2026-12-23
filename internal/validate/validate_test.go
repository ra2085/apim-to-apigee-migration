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

package validate

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/ra2085/apim-to-apigee-migration/internal/rest"
)

func TestValidateCatchesSecurityRulesAndServerEndpoint(t *testing.T) {
	dir := t.TempDir()
	apiproxy := filepath.Join(dir, "bad", "apiproxy")
	for _, s := range []string{"policies", "proxies", "targets"} {
		_ = os.MkdirAll(filepath.Join(apiproxy, s), 0o755)
	}
	_ = os.WriteFile(filepath.Join(apiproxy, "policies", "RF.xml"), []byte(`<RaiseFault name="RF"/>`), 0o644)
	_ = os.WriteFile(filepath.Join(apiproxy, "policies", "CORS.xml"), []byte(`<CORS name="CORS"><AllowOrigins>*</AllowOrigins><AllowCredentials>true</AllowCredentials></CORS>`), 0o644)
	_ = os.WriteFile(filepath.Join(apiproxy, "policies", "AC.xml"), []byte(`<AccessControl name="AC"><ValidateBasedOn>X_FORWARDED_FOR_LAST_IP</ValidateBasedOn></AccessControl>`), 0o644)
	_ = os.WriteFile(filepath.Join(apiproxy, "policies", "AM.xml"), []byte(`<AssignMessage name="AM"><Remove><Headers/></Remove><AssignVariable><Name>x</Name><Template>{firstnonnull(a, 'b')}</Template></AssignVariable></AssignMessage>`), 0o644)
	_ = os.WriteFile(filepath.Join(apiproxy, "proxies", "default.xml"), []byte(`<ProxyEndpoint name="default">
		<DefaultFaultRule name="d"><AlwaysEnforce>true</AlwaysEnforce><Step><Name>RF</Name></Step></DefaultFaultRule>
		<PreFlow><Request><Step><Name>CORS</Name></Step><Step><Name>AC</Name></Step><Step><Name>AM</Name></Step><Step><Name>MISSING</Name></Step></Request></PreFlow>
		<RouteRule name="r"><TargetEndpoint>nope</TargetEndpoint></RouteRule>
	</ProxyEndpoint>`), 0o644)

	called := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("action") == "validate" {
			called = true
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	rep, err := Run(context.Background(), rest.New(rest.StaticTokenProvider{Value: "tok"}), Options{
		Dir:            dir,
		Org:            "my-org",
		ApigeeEndpoint: srv.URL,
	})
	if err != nil {
		t.Fatalf("Run failed: %v", err)
	}
	if !called {
		t.Fatal("expected server-side ?action=validate call")
	}
	seen := map[string]bool{}
	for _, f := range rep.Findings {
		seen[f.RuleID] = true
	}
	for _, want := range []string{"SEC-005", "SEC-006", "SEC-007", "SEC-011", "SEC-013", "BN-010", "PD-001"} {
		if !seen[want] {
			t.Fatalf("expected rule %s, got %+v", want, rep.Findings)
		}
	}
}
