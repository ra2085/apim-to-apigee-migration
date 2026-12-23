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

package extract

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ra2085/apim-to-apigee-migration/internal/rest"
)

func TestNormalizePolicyXMLCSharpExpressions(t *testing.T) {
	raw := `<policies>
  <inbound>
    <!-- comment with </choose> -->
    <choose>
      <when condition="@(context.Request.Body.As<JObject>()["x"] != null && (int)context.Variables["n"] < 18 && '@' != '<')">
        <set-variable name="msg" value="@{ var s = @"<tag>"; var i = $"<{1 + 2}>"; return s + i; }" />
      </when>
    </choose>
    <validate-jwt header-name="Authorization" />
  </inbound>
</policies>`

	got, err := NormalizePolicyXML(raw)
	if err != nil {
		t.Fatalf("NormalizePolicyXML failed: %v", err)
	}
	if !strings.Contains(got, "As&lt;JObject&gt;()") {
		t.Fatalf("expected escaped generic, got: %s", got)
	}
	if !strings.Contains(got, "<validate-jwt") {
		t.Fatalf("downstream validate-jwt was lost: %s", got)
	}
}

func TestNormalizePolicyXMLFailsClosedOnUnterminated(t *testing.T) {
	raw := `<policies><inbound><set-variable name="x" value="@(context.Request.Headers["a"]" /></inbound></policies>`
	if _, err := NormalizePolicyXML(raw); err == nil {
		t.Fatal("expected error for unterminated C# expression")
	}
}

func TestSafeIDRejectsTraversal(t *testing.T) {
	for _, bad := range []string{"", ".", "..", "../etc", `a\b`, "a/b", "a\x00b"} {
		if err := SafeID(bad); err == nil {
			t.Fatalf("expected SafeID(%q) to fail", bad)
		}
	}
}

func TestIsValidApigeeKey(t *testing.T) {
	if !IsValidApigeeKey("abc-123_XYZ") {
		t.Fatal("expected valid key to pass")
	}
	if !IsValidApigeeKey(strings.Repeat("a", 2048)) {
		t.Fatal("expected 2048-byte key to pass")
	}
	for _, bad := range []string{"", strings.Repeat("a", 2049), "a+b", "a/b", "a=b", "a b"} {
		if IsValidApigeeKey(bad) {
			t.Fatalf("expected invalid key (len=%d) to fail", len(bad))
		}
	}
}

func TestRedactPolicyXML(t *testing.T) {
	xmlIn := `<policies><inbound>
		<authentication-basic username="svc-user" password="plain-password" />
		<set-header name="Authorization"><value>Bearer fake-secret-token-value-123456</value></set-header>
		<set-header name="X-Env"><value>{{env-name}}</value></set-header>
		<set-header name="X-Conn"><value>AccountKey=ZmFrZS10ZXN0LWtleS0wMDAwMDAwMDAwMDAwMDAwMDAwMDAwMDA=</value></set-header>
		<validate-jwt header-name="Authorization"><issuer-signing-keys><key>c3VwZXItc2VjcmV0LWtleQ==</key></issuer-signing-keys></validate-jwt>
	</inbound></policies>`

	out, entries, err := redactPolicyXML(xmlIn, "api:test")
	if err != nil {
		t.Fatalf("redactPolicyXML failed: %v", err)
	}
	for _, leak := range []string{"svc-user", "plain-password", "fake-secret-token-value-123456", "ZmFrZS10ZXN0LWtleS0wMDAwMDAwMDAwMDAwMDAwMDAwMDAwMDA=", "c3VwZXItc2VjcmV0LWtleQ=="} {
		if strings.Contains(out, leak) {
			t.Fatalf("secret %q leaked into output: %s", leak, out)
		}
	}
	if !strings.Contains(out, "{{env-name}}") {
		t.Fatalf("named value reference should be preserved: %s", out)
	}
	if len(entries) < 5 {
		t.Fatalf("expected >= 5 manifest entries, got %d", len(entries))
	}
}

func TestParseExportLinkVariants(t *testing.T) {
	cases := []string{
		`{"value":{"link":"https://blob/1"}}`,
		`{"properties":{"value":{"link":"https://blob/2"}}}`,
		`{"link":"https://blob/3"}`,
	}
	for i, c := range cases {
		if got := parseExportLink([]byte(c)); got == "" {
			t.Fatalf("case %d failed to parse link", i)
		}
	}
}

func TestFromARMPaginationAndNoSecretEndpoints(t *testing.T) {
	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "listSecrets") || strings.Contains(r.URL.Path, "listValue") {
			t.Errorf("read-only extractor called forbidden secret endpoint: %s", r.URL.Path)
			w.WriteHeader(http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		p := r.URL.Path
		switch {
		case strings.HasSuffix(p, "/service/demo"):
			_, _ = w.Write([]byte(`{"sku":{"name":"StandardV2"},"properties":{"gatewayUrl":"https://demo.azure-api.net","virtualNetworkType":"None"}}`))
		case strings.HasSuffix(p, "/apis") && r.URL.Query().Get("page") == "":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"value":    []map[string]any{{"name": "orders", "properties": map[string]any{"displayName": "Orders", "path": "orders", "type": "http"}}},
				"nextLink": srvURL + p + "?page=2&api-version=2024-05-01",
			})
		case strings.HasSuffix(p, "/apis") && r.URL.Query().Get("page") == "2":
			_, _ = w.Write([]byte(`{"value":[{"name":"billing","properties":{"displayName":"Billing","path":"billing","type":"soap"}}]}`))
		case strings.HasSuffix(p, "/apis/orders") && r.URL.Query().Get("export") == "true":
			_, _ = w.Write([]byte(`{"value":{"link":"` + srvURL + `/blob/orders?sig=fake"}}`))
		case strings.HasSuffix(p, "/apis/billing") && r.URL.Query().Get("export") == "true":
			_, _ = w.Write([]byte(`{"properties":{"value":{"link":"` + srvURL + `/blob/billing?sig=fake"}}}`))
		case p == "/blob/orders":
			_, _ = w.Write([]byte(`{"openapi":"3.0.3","info":{"title":"Orders","version":"1.0"},"paths":{},"components":{"examples":{"a":{"value":"drop"}}}}`))
		case p == "/blob/billing":
			_, _ = w.Write([]byte(`<definitions name="Billing"/>`))
		case strings.Contains(p, "/policies/policy"):
			_, _ = w.Write([]byte(`{"properties":{"value":"<policies><inbound><base/></inbound></policies>"}}`))
		case strings.HasSuffix(p, "/workspaces"):
			w.WriteHeader(http.StatusForbidden)
		default:
			_, _ = w.Write([]byte(`{"value":[]}`))
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	c := rest.New(rest.StaticTokenProvider{Value: "tok"})
	c.BaseBackoff = time.Millisecond
	out := t.TempDir()
	inv, _, err := FromARM(context.Background(), c, ARMConfig{
		Endpoint:       srv.URL,
		SubscriptionID: "sub-1",
		ResourceGroup:  "rg-1",
		ServiceName:    "demo",
		OutDir:         out,
	})
	if err != nil {
		t.Fatalf("FromARM failed: %v", err)
	}
	if len(inv.APIs) != 2 {
		t.Fatalf("expected 2 APIs across 2 pages, got %d", len(inv.APIs))
	}
	specBytes, err := os.ReadFile(filepath.Join(out, "specs", "orders.json"))
	if err != nil || strings.Contains(string(specBytes), "drop") {
		t.Fatalf("expected OpenAPI example stripped, err=%v body=%s", err, string(specBytes))
	}
}
