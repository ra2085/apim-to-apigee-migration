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

package assess

import (
	"strings"
	"testing"

	"github.com/ra2085/apim-to-apigee-migration/internal/model"
)

func TestAssessScoringCyclesAndCollisions(t *testing.T) {
	inv := &model.Inventory{
		Service:                  model.ServiceMetadata{Name: "demo"},
		ValidatedAgainstLiveAPIM: false,
		GlobalPolicy: &model.PolicyDoc{
			Scope: "global",
			XML:   `<policies><inbound><cors/></inbound></policies>`,
		},
		PolicyFragments: []model.PolicyDoc{
			{ID: "f1", Scope: "fragment", XML: `<fragment><include-fragment fragment-id="f2"/></fragment>`},
			{ID: "f2", Scope: "fragment", XML: `<fragment><include-fragment fragment-id="f1"/></fragment>`},
		},
		APIs: []model.API{
			{
				ID:                   "public-jwt",
				DisplayName:          "Public JWT",
				Path:                 "orders",
				Type:                 "http",
				SubscriptionRequired: false,
				Gateways:             []string{"managed"},
				Policy:               &model.PolicyDoc{XML: `<policies><inbound><base/><validate-jwt/></inbound></policies>`},
			},
			{
				ID:                   "Orders-Dup",
				DisplayName:          "Orders Dup",
				Path:                 "Orders",
				Type:                 "http",
				SubscriptionRequired: true,
				Gateways:             []string{"managed"},
				Spec:                 &model.SpecRef{IsYAML: true, IsOpenAPI31: true, SizeBytes: 4 * 1024 * 1024},
				Policy:               &model.PolicyDoc{XML: `<policies><inbound><include-fragment fragment-id="f1"/><limit-concurrency key="k" max-count="5"/></inbound></policies>`},
			},
		},
	}

	rep, err := Run(inv)
	if err != nil {
		t.Fatalf("Run failed: %v", err)
	}
	if rep.Watermark != model.OfflineWatermark {
		t.Fatalf("expected offline watermark, got %q", rep.Watermark)
	}
	if rep.Summary.StandardEligible != 1 || rep.Summary.ExtensibleRequired != 1 {
		t.Fatalf("unexpected metering counts: %+v", rep.Summary)
	}
	if rep.Summary.Tier1Green != 1 || rep.Summary.Tier4Red != 1 {
		t.Fatalf("unexpected tier counts: %+v", rep.Summary)
	}
	if !rep.APIs[1].BaseOmitted {
		t.Fatal("expected BaseOmitted=true on Orders-Dup")
	}
	if rep.EnvMetering.FlowHookRecommended {
		t.Fatal("FlowHookRecommended must be false when <base/> is omitted and Standard proxy exists")
	}
	md := RenderMarkdown(rep)
	for _, want := range []string{model.OfflineWatermark, "ROUTE-BASEPATH-COLLISION", "FRAG-CYCLE", "SPEC-OAS31-YAML-SIZE", "COST-FLOWHOOK-MIX"} {
		if !strings.Contains(md, want) {
			t.Fatalf("expected %q in markdown report:\n%s", want, md)
		}
	}
	// JIT suppression: workspaces=0 so CAP-LIMIT must not trigger.
	if strings.Contains(md, "CAP-LIMIT") {
		t.Fatalf("unexpected CAP-LIMIT warning when under all limits")
	}
}
