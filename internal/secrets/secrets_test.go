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

package secrets

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/ra2085/apim-to-apigee-migration/internal/rest"
)

func TestSyncRequiresExplicitModeAndAuditAck(t *testing.T) {
	c := rest.New(rest.StaticTokenProvider{Value: "tok"})
	if _, err := Sync(context.Background(), c, c, Config{}); !errors.Is(err, ErrInvalidKeyMode) {
		t.Fatalf("expected ErrInvalidKeyMode, got %v", err)
	}
	if _, err := Sync(context.Background(), c, c, Config{
		SubscriptionID: "sub-1", ResourceGroup: "rg-1", ServiceName: "svc",
		Org: "org", Env: "env", KeyMode: KeyModePreserve, DryRun: false,
	}); !errors.Is(err, ErrAuditAckRequired) {
		t.Fatalf("expected ErrAuditAckRequired, got %v", err)
	}
}

func TestSyncPreserveRevokesBeforeBindAndHidesSecrets(t *testing.T) {
	const (
		fakePrimary   = "legacy-primary-key-0001"
		fakeSecondary = "legacy-secondary-key-0002"
		fakeAutoKey   = "auto-generated-knew-9999"
		fakeEmail     = "alice.synthetic@example.invalid"
		fakeNVSecret  = "super-secret-nv-value-0001"
	)

	var mu sync.Mutex
	var events []string
	kvmCreated := false
	devCreated := false
	agCreated := false

	azSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		p := r.URL.Path
		switch {
		case strings.HasSuffix(p, "/workspaces"):
			_, _ = w.Write([]byte(`{"value":[]}`))
		case strings.HasSuffix(p, "/namedValues"):
			_, _ = w.Write([]byte(`{"value":[
				{"name":"plain-nv","properties":{"secret":false}},
				{"name":"kv-nv","properties":{"secret":true,"keyVault":{"secretIdentifier":"https://vault.example/secrets/x"}}},
				{"name":"sec-nv","properties":{"secret":true}}
			]}`))
		case strings.HasSuffix(p, "/namedValues/sec-nv/listValue"):
			_, _ = w.Write([]byte(`{"value":"` + fakeNVSecret + `"}`))
		case strings.HasSuffix(p, "/subscriptions"):
			_, _ = w.Write([]byte(`{"value":[
				{"name":"master","properties":{"scope":"/apis","state":"active"}},
				{"name":"sub-cancelled","properties":{"scope":"/products/starter","state":"cancelled"}},
				{"name":"sub-submitted","properties":{"scope":"/products/starter","state":"submitted"}},
				{"name":"sub-invalid","properties":{"scope":"/products/starter","state":"active"}},
				{"name":"sub-susp","properties":{"scope":"/products/starter","state":"suspended","ownerId":"/users/u1"}},
				{"name":"sub-shared","properties":{"scope":"/products/starter","state":"active"}}
			]}`))
		case strings.HasSuffix(p, "/subscriptions/master/listSecrets"):
			t.Errorf("must never call listSecrets on master subscription")
			w.WriteHeader(http.StatusForbidden)
		case strings.HasSuffix(p, "/subscriptions/sub-invalid/listSecrets"):
			_, _ = w.Write([]byte(`{"primaryKey":"bad+key/with="}`))
		case strings.HasSuffix(p, "/subscriptions/sub-susp/listSecrets"):
			_, _ = w.Write([]byte(`{"primaryKey":"` + fakePrimary + `","secondaryKey":"` + fakeSecondary + `"}`))
		case strings.HasSuffix(p, "/subscriptions/sub-shared/listSecrets"):
			_, _ = w.Write([]byte(`{"primaryKey":"shared-key-0003"}`))
		case strings.HasSuffix(p, "/users/u1"):
			_, _ = w.Write([]byte(`{"properties":{"email":"` + fakeEmail + `","firstName":"Alice","lastName":"Example"}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer azSrv.Close()

	apigeeSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		bodyBytes, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		p := r.URL.Path
		switch {
		case r.Method == "GET" && strings.HasSuffix(p, "/keyvaluemaps/apim-migrated-secrets"):
			if !kvmCreated {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_, _ = w.Write([]byte(`{"name":"apim-migrated-secrets","encrypted":true,"maskedValues":true}`))
		case r.Method == "POST" && strings.HasSuffix(p, "/keyvaluemaps"):
			var b map[string]any
			_ = json.Unmarshal(bodyBytes, &b)
			if b["maskedValues"] != true {
				t.Errorf("expected maskedValues=true on KVM create")
			}
			kvmCreated = true
			_, _ = w.Write([]byte(`{}`))
		case r.Method == "POST" && strings.HasSuffix(p, "/keyvaluemaps/apim-migrated-secrets/entries"):
			_, _ = w.Write([]byte(`{}`))
		case r.Method == "GET" && strings.Contains(p, "/developers/") && !strings.Contains(p, "/apps"):
			if !devCreated {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_, _ = w.Write([]byte(`{}`))
		case r.Method == "POST" && strings.HasSuffix(p, "/developers"):
			devCreated = true
			_, _ = w.Write([]byte(`{}`))
		case r.Method == "GET" && strings.HasSuffix(p, "/appgroups/apim-migrated-shared"):
			if !agCreated {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_, _ = w.Write([]byte(`{}`))
		case r.Method == "POST" && strings.HasSuffix(p, "/appgroups"):
			agCreated = true
			_, _ = w.Write([]byte(`{}`))
		case r.Method == "GET" && strings.Contains(p, "/apps/apim-"):
			w.WriteHeader(http.StatusNotFound)
		case r.Method == "POST" && strings.HasSuffix(p, "/apps"):
			var b map[string]any
			_ = json.Unmarshal(bodyBytes, &b)
			if _, hasProd := b["apiProducts"]; hasProd {
				t.Errorf("app create must not bind apiProducts before key revocation")
			}
			_, _ = w.Write([]byte(`{"name":"` + b["name"].(string) + `","credentials":[{"consumerKey":"` + fakeAutoKey + `","status":"approved"}]}`))
		case r.Method == "POST" && strings.HasSuffix(p, "/keys"):
			var b map[string]string
			_ = json.Unmarshal(bodyBytes, &b)
			if len(b["consumerSecret"]) != 43 {
				t.Errorf("expected 43-char CSPRNG consumerSecret, got len=%d", len(b["consumerSecret"]))
			}
			events = append(events, "create:"+b["consumerKey"])
			_, _ = w.Write([]byte(`{}`))
		case r.Method == "POST" && strings.Contains(p, "/keys/") && r.URL.Query().Get("action") == "revoke":
			if r.Header.Get("Content-Type") != "application/octet-stream" || len(bodyBytes) != 0 {
				t.Errorf("revoke must use empty application/octet-stream body; got ct=%q len=%d", r.Header.Get("Content-Type"), len(bodyBytes))
			}
			events = append(events, "revoke:"+p[strings.LastIndex(p, "/")+1:])
			_, _ = w.Write([]byte(`{}`))
		case r.Method == "POST" && strings.Contains(p, "/keys/"):
			events = append(events, "bind:"+p[strings.LastIndex(p, "/")+1:])
			_, _ = w.Write([]byte(`{}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer apigeeSrv.Close()

	azClient := rest.New(rest.StaticTokenProvider{Value: "az"})
	apigeeClient := rest.New(rest.StaticTokenProvider{Value: "gcp"})
	res, err := Sync(context.Background(), azClient, apigeeClient, Config{
		ARMEndpoint:         azSrv.URL,
		SubscriptionID:      "sub-1",
		ResourceGroup:       "rg-1",
		ServiceName:         "demo",
		ApigeeEndpoint:      apigeeSrv.URL,
		Org:                 "my-org",
		Env:                 "prod",
		KeyMode:             KeyModePreserve,
		AckAuditLogExposure: true,
	})
	if err != nil {
		t.Fatalf("Sync failed: %v", err)
	}
	if res.NamedValuesSynced != 1 || res.NamedValuesDeferred != 1 || res.MasterBlocked != 1 ||
		res.SubscriptionsSkipped != 2 || res.KeysInvalid != 1 || res.DevelopersEnsured != 1 ||
		res.AppGroupsEnsured != 1 || res.AppsEnsured != 2 || res.KeysImported != 3 ||
		res.KeysGenerated != 2 || res.KeysDeleted != 0 || res.KeysRevoked != 3 {
		t.Fatalf("unexpected result: %+v", res)
	}

	// Verify suspended key is created -> revoked -> bound in exact order.
	idx := func(ev string) int {
		for i, e := range events {
			if e == ev {
				return i
			}
		}
		return -1
	}
	for _, k := range []string{fakePrimary, fakeSecondary} {
		c, r, b := idx("create:"+k), idx("revoke:"+k), idx("bind:"+k)
		if c < 0 || r < 0 || b < 0 || !(c < r && r < b) {
			t.Fatalf("expected create < revoke < bind for %s; got events=%v", k, events)
		}
	}

	// Verify zero secrets or emails leak into JSON summary.
	rawOut, _ := json.Marshal(res)
	outStr := string(rawOut)
	for _, sensitive := range []string{fakePrimary, fakeSecondary, fakeAutoKey, fakeEmail, fakeNVSecret} {
		if strings.Contains(outStr, sensitive) {
			t.Fatalf("sensitive value %q leaked into Result JSON: %s", sensitive, outStr)
		}
	}
}

func TestSyncSingleKeyDeletesAutoKeyAndRotatePreSkipsListSecrets(t *testing.T) {
	for _, mode := range []struct {
		name      string
		keyMode   string
		singleKey bool
	}{
		{"single-key", KeyModePreserve, true},
		{"rotate-pre", KeyModeRotatePre, false},
	} {
		t.Run(mode.name, func(t *testing.T) {
			deleted := false
			azSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				p := r.URL.Path
				switch {
				case strings.HasSuffix(p, "/workspaces"):
					_, _ = w.Write([]byte(`{"value":[]}`))
				case strings.HasSuffix(p, "/subscriptions"):
					_, _ = w.Write([]byte(`{"value":[{"name":"s1","properties":{"scope":"/products/p1","state":"active"}}]}`))
				case strings.Contains(p, "listSecrets"):
					if mode.keyMode == KeyModeRotatePre {
						t.Errorf("rotate-pre must never call listSecrets")
					}
					_, _ = w.Write([]byte(`{"primaryKey":"keep-me-123"}`))
				default:
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			defer azSrv.Close()

			apigeeSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				p := r.URL.Path
				switch {
				case r.Method == "GET" && strings.Contains(p, "/appgroups/") && !strings.Contains(p, "/apps"):
					_, _ = w.Write([]byte(`{}`))
				case r.Method == "GET" && strings.Contains(p, "/apps/"):
					w.WriteHeader(http.StatusNotFound)
				case r.Method == "POST" && strings.HasSuffix(p, "/apps"):
					_, _ = w.Write([]byte(`{"name":"apim-s1","credentials":[{"consumerKey":"knew-1"}]}`))
				case r.Method == "DELETE" && strings.HasSuffix(p, "/keys/knew-1"):
					deleted = true
					_, _ = w.Write([]byte(`{}`))
				default:
					_, _ = w.Write([]byte(`{}`))
				}
			}))
			defer apigeeSrv.Close()

			c := rest.New(rest.StaticTokenProvider{Value: "tok"})
			res, err := Sync(context.Background(), c, c, Config{
				ARMEndpoint:         azSrv.URL,
				SubscriptionID:      "sub",
				ResourceGroup:       "rg",
				ServiceName:         "svc",
				ApigeeEndpoint:      apigeeSrv.URL,
				Org:                 "org",
				KeyMode:             mode.keyMode,
				SingleKey:           mode.singleKey,
				AckAuditLogExposure: true,
				SkipNamedValues:     true,
			})
			if err != nil {
				t.Fatalf("Sync failed: %v", err)
			}
			if deleted != mode.singleKey || (mode.singleKey && res.KeysDeleted != 1) {
				t.Fatalf("unexpected delete state deleted=%v res=%+v", deleted, res)
			}
		})
	}
}

func TestSyncRefusesUnmaskedKVMAndRedactsError(t *testing.T) {
	azSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/workspaces") {
			_, _ = w.Write([]byte(`{"value":[]}`))
			return
		}
		_, _ = w.Write([]byte(`{"value":[{"name":"s","properties":{"secret":true}}]}`))
	}))
	defer azSrv.Close()

	apigeeSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"name":"apim-migrated-secrets","encrypted":true,"maskedValues":false}`))
	}))
	defer apigeeSrv.Close()

	c := rest.New(rest.StaticTokenProvider{Value: "tok"})
	_, err := Sync(context.Background(), c, c, Config{
		ARMEndpoint:       azSrv.URL,
		SubscriptionID:    "sub",
		ResourceGroup:     "rg",
		ServiceName:       "svc",
		ApigeeEndpoint:    apigeeSrv.URL,
		Org:               "org",
		Env:               "prod",
		KeyMode:           KeyModeRotatePre,
		SkipSubscriptions: true,
	})
	if err == nil || !strings.Contains(err.Error(), "maskedValues is false") {
		t.Fatalf("expected unmasked KVM refusal, got %v", err)
	}

	got := safeErr("bind", &rest.HTTPStatusError{
		Method:     "POST",
		URL:        "https://apigee.googleapis.com/v1/organizations/o/developers/secret@example.com/apps/a/keys/RAWKEY123",
		StatusCode: 500,
		Snippet:    "echo RAWKEY123 secret@example.com",
	}).Error()
	if strings.Contains(got, "RAWKEY123") || strings.Contains(got, "secret@example.com") {
		t.Fatalf("safeErr leaked secret/email: %s", got)
	}
}
