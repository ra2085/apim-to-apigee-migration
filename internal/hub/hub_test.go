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

package hub

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/ra2085/apim-to-apigee-migration/internal/model"
	"github.com/ra2085/apim-to-apigee-migration/internal/rest"
)

func TestSyncCreatesPluginAndDetectsHTTP200Error(t *testing.T) {
	var collectCalls atomic.Int32
	var pluginCreated atomic.Bool
	var instanceCreated atomic.Bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "enableAction") {
			t.Errorf("must not call :enableAction")
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/plugins/apim2apigee"):
			w.WriteHeader(http.StatusNotFound)
		case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/plugins"):
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			for _, forbidden := range []string{"hostingService", "configTemplate", "type"} {
				if _, ok := body[forbidden]; ok {
					t.Errorf("plugin create must omit %q", forbidden)
				}
			}
			pluginCreated.Store(true)
			_, _ = w.Write([]byte(`{}`))
		case r.Method == "GET" && strings.Contains(r.URL.Path, "/instances/"):
			w.WriteHeader(http.StatusNotFound)
		case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/instances"):
			instanceCreated.Store(true)
			_, _ = w.Write([]byte(`{"done":true}`))
		case r.Method == "GET" && strings.Contains(r.URL.Path, "/attributes/"):
			w.WriteHeader(http.StatusNotFound)
		case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/attributes"):
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["scope"] != "API" {
				t.Errorf("expected API-scoped attribute, got %v", body["scope"])
			}
			_, _ = w.Write([]byte(`{}`))
		case r.Method == "POST" && strings.HasSuffix(r.URL.Path, ":collectApiData"):
			n := collectCalls.Add(1)
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			list := body["apiData"].(map[string]any)["apiMetadataList"].(map[string]any)["apiMetadata"].([]any)
			if len(list) != 1 {
				t.Errorf("expected 1 APIMetadata per call, got %d", len(list))
			}
			apiObj := list[0].(map[string]any)["api"].(map[string]any)
			if _, hasFP := apiObj["fingerprint"]; hasFP {
				t.Errorf("api.fingerprint must be omitted")
			}
			if n == 2 {
				_, _ = w.Write([]byte(`{"done":true,"error":{"code":3,"message":"invalid spec"}}`))
				return
			}
			_, _ = w.Write([]byte(`{"done":true}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	invDir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(invDir, "specs"), 0o755)
	_ = os.WriteFile(filepath.Join(invDir, "specs", "a.json"), []byte(`{"openapi":"3.0.0"}`), 0o644)

	inv := &model.Inventory{
		Service: model.ServiceMetadata{Name: "demo"},
		APIs: []model.API{
			{ID: "a", DisplayName: "API A", Path: "a", Type: "http", APIVersion: "v2", Revision: "1", ResourceURI: "apim2apigee://mock/demo/apis/a", Spec: &model.SpecRef{Format: "openapi", MediaType: "application/json", Relative: "specs/a.json"}},
			{ID: "b", DisplayName: "API B", Path: "b", Type: "http", Revision: "1", ResourceURI: "apim2apigee://mock/demo/apis/b"},
		},
	}

	c := rest.New(rest.StaticTokenProvider{Value: "tok"})
	_, err := Sync(context.Background(), c, SyncConfig{
		Endpoint:     srv.URL,
		Project:      "hub-proj",
		Location:     "us-central1",
		InventoryDir: invDir,
	}, inv, nil)
	if err == nil || !strings.Contains(err.Error(), "invalid spec") {
		t.Fatalf("expected Operation.error to be returned, got %v", err)
	}
	if !pluginCreated.Load() || !instanceCreated.Load() || collectCalls.Load() != 2 {
		t.Fatalf("unexpected call state plugin=%v inst=%v collect=%d", pluginCreated.Load(), instanceCreated.Load(), collectCalls.Load())
	}
}

func TestSyncAutoDetectsSystemPluginAndEnrichesOnly(t *testing.T) {
	var patchedBody map[string]any
	var patchCount atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, ":collectApiData") || strings.Contains(r.URL.Path, "/plugins/apim2apigee") {
			t.Errorf("must not run Path B when system-azure-apim instance matches: %s %s", r.Method, r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/plugins/system-azure-apim/instances"):
			_, _ = w.Write([]byte(`{"pluginInstances":[{"name":"projects/hub-proj/locations/us-central1/plugins/system-azure-apim/instances/az-1","additionalConfig":{"subscription_id":{"stringValue":"sub-1"},"resource_group":{"stringValue":"rg-1"},"service_name":{"stringValue":"demo"}}}]}`))
		case r.Method == "GET" && strings.Contains(r.URL.Path, "/attributes/"):
			_, _ = w.Write([]byte(`{}`))
		case r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/apis"):
			_, _ = w.Write([]byte(`{"apis":[{"name":"projects/hub-proj/locations/us-central1/apis/orders","displayName":"Orders API","attributes":{"projects/hub-proj/locations/us-central1/attributes/owner-team":{"stringValues":{"values":["checkout"]}}}},{"name":"projects/hub-proj/locations/us-central1/apis/dup1","displayName":"Dup"},{"name":"projects/hub-proj/locations/us-central1/apis/dup2","displayName":"dup"}]}`))
		case r.Method == "PATCH" && strings.HasSuffix(r.URL.Path, "/apis/orders"):
			if r.URL.Query().Get("updateMask") != "attributes" {
				t.Errorf("expected updateMask=attributes, got %q", r.URL.Query().Get("updateMask"))
			}
			_ = json.NewDecoder(r.Body).Decode(&patchedBody)
			patchCount.Add(1)
			_, _ = w.Write([]byte(`{}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	inv := &model.Inventory{
		Source:  model.SourceInfo{Kind: "arm", SubscriptionID: "SUB-1", ResourceGroup: "RG-1", ServiceName: "demo"},
		Service: model.ServiceMetadata{Name: "demo"},
		APIs: []model.API{
			{ID: "orders", DisplayName: "orders api", ResourceURI: "subscriptions/sub-1/resourceGroups/rg-1/service/demo/apis/orders"},
			{ID: "missing", DisplayName: "No Match", ResourceURI: "subscriptions/sub-1/resourceGroups/rg-1/service/demo/apis/missing"},
			{ID: "dup", DisplayName: "Dup", ResourceURI: "subscriptions/sub-1/resourceGroups/rg-1/service/demo/apis/dup"},
		},
	}
	rep := &model.AssessmentReport{
		APIs: []model.APIAssessment{{ID: "orders", Wave: 1, Tier: 1, TierLabel: "Green"}},
	}

	c := rest.New(rest.StaticTokenProvider{Value: "tok"})
	res, err := Sync(context.Background(), c, SyncConfig{
		Endpoint: srv.URL,
		Project:  "hub-proj",
		Location: "us-central1",
	}, inv, rep)
	if err != nil {
		t.Fatalf("Sync failed: %v", err)
	}
	if res.Mode != "enrich-only" || res.APIsEnriched != 1 || res.APIsUnmatched != 2 || patchCount.Load() != 1 {
		t.Fatalf("unexpected enrich result: %+v patchCount=%d", res, patchCount.Load())
	}
	attrs := patchedBody["attributes"].(map[string]any)
	if _, ok := attrs["projects/hub-proj/locations/us-central1/attributes/owner-team"]; !ok {
		t.Fatalf("existing unrelated attribute was dropped: %+v", attrs)
	}
	if _, ok := attrs["projects/hub-proj/locations/us-central1/attributes/migration-wave"]; !ok {
		t.Fatalf("expected migration-wave attribute: %+v", attrs)
	}
}
