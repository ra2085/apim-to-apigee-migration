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

// Package assess resolves Azure APIM policy inheritance (<base/> and
// <include-fragment/>), scores migration complexity (Tier 1-4), classifies
// Standard vs. Extensible proxy metering, checks Apigee X capacity limits, and
// writes just-in-time warnings alongside MD/CSV/JSON reports.
package assess

import (
	"encoding/csv"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/ra2085/apim-to-apigee-migration/internal/model"
)

const (
	maxFragmentDepth = 16
	maxResolvedNodes = 2000

	apigeeBufferedPayloadMB = 30.0
	apigeeYAML31MaxBytes    = 3 * 1024 * 1024
	apigeeMaxSpaces         = 20
	apigeeMaxSharedFlowsEnv = 150
	apigeeMaxPDUsInstance   = 6000
	apigeeWarnPDUsInstance  = 4500
	apigeeMaxFlowsPerProxy  = 200
)

// StandardApigeePolicies lists the 18 verified Standard-tier Apigee X policies.
var StandardApigeePolicies = map[string]bool{
	"AccessControl":     true,
	"AssertCondition":   true,
	"CORS":              true,
	"DecodeJWT":         true,
	"ExternalCallout":   true,
	"GraphQL":           true,
	"HMAC":              true,
	"HTTPModifier":      true,
	"JSONtoXML":         true,
	"MessageValidation": true,
	"OASValidation":     true,
	"PublishMessage":    true,
	"RaiseFault":        true,
	"ReadPropertySet":   true,
	"SpikeArrest":       true,
	"VerifyIAM":         true,
	"VerifyJWT":         true,
	"XMLtoJSON":         true,
}

// PolicyRule describes how one Azure APIM policy element maps to Apigee X.
type PolicyRule struct {
	Tier         string // "A", "B", "C"
	ApigeeTarget string // primary Apigee policy name or empty if infra/manual
	Extensible   bool
}

// PolicyRegistry is the single source of truth for APIM policy classification.
var PolicyRegistry = map[string]PolicyRule{
	// Tier A: Direct / deterministic
	"set-header":                 {Tier: "A", ApigeeTarget: "HTTPModifier", Extensible: false},
	"set-query-parameter":        {Tier: "A", ApigeeTarget: "HTTPModifier", Extensible: false},
	"set-method":                 {Tier: "A", ApigeeTarget: "HTTPModifier", Extensible: false},
	"set-status":                 {Tier: "A", ApigeeTarget: "HTTPModifier", Extensible: false},
	"cors":                       {Tier: "A", ApigeeTarget: "CORS", Extensible: false},
	"ip-filter":                  {Tier: "A", ApigeeTarget: "CloudArmor", Extensible: false},
	"check-header":               {Tier: "A", ApigeeTarget: "AssertCondition", Extensible: false},
	"validate-jwt":               {Tier: "A", ApigeeTarget: "VerifyJWT", Extensible: false},
	"authentication-basic":       {Tier: "A", ApigeeTarget: "BasicAuthentication", Extensible: true},
	"authentication-certificate": {Tier: "A", ApigeeTarget: "SSLInfo", Extensible: false},
	"rewrite-uri":                {Tier: "A", ApigeeTarget: "AssignMessage", Extensible: true},
	"return-response":            {Tier: "A", ApigeeTarget: "RaiseFault", Extensible: false},
	"mock-response":              {Tier: "A", ApigeeTarget: "AssignMessage", Extensible: true},
	"set-backend-service":        {Tier: "A", ApigeeTarget: "TargetServer", Extensible: false},
	"cache-lookup":               {Tier: "A", ApigeeTarget: "ResponseCache", Extensible: true},
	"cache-store":                {Tier: "A", ApigeeTarget: "ResponseCache", Extensible: true},
	"cache-remove-value":         {Tier: "A", ApigeeTarget: "InvalidateCache", Extensible: true},
	"xml-to-json":                {Tier: "A", ApigeeTarget: "XMLtoJSON", Extensible: false},
	"json-to-xml":                {Tier: "A", ApigeeTarget: "JSONtoXML", Extensible: false},
	"xsl-transform":              {Tier: "A", ApigeeTarget: "XSLTransform", Extensible: true},
	"rate-limit":                 {Tier: "A", ApigeeTarget: "Quota", Extensible: true},
	"rate-limit-by-key":          {Tier: "A", ApigeeTarget: "Quota", Extensible: true},
	"quota":                      {Tier: "A", ApigeeTarget: "Quota", Extensible: true},
	"quota-by-key":               {Tier: "A", ApigeeTarget: "Quota", Extensible: true},

	// Tier B: Semantic-gap / assisted
	"choose":                             {Tier: "B", ApigeeTarget: "Condition", Extensible: false},
	"send-request":                       {Tier: "B", ApigeeTarget: "ServiceCallout", Extensible: true},
	"send-one-way-request":               {Tier: "B", ApigeeTarget: "ServiceCallout", Extensible: true},
	"retry":                              {Tier: "B", ApigeeTarget: "LoadBalancer", Extensible: false},
	"set-body":                           {Tier: "B", ApigeeTarget: "AssignMessage", Extensible: true},
	"set-variable":                       {Tier: "B", ApigeeTarget: "AssignMessage", Extensible: true},
	"authentication-managed-identity":    {Tier: "B", ApigeeTarget: "ServiceCallout", Extensible: true},
	"validate-content":                   {Tier: "B", ApigeeTarget: "OASValidation", Extensible: false},
	"validate-parameters":                {Tier: "B", ApigeeTarget: "OASValidation", Extensible: false},
	"validate-headers":                   {Tier: "B", ApigeeTarget: "OASValidation", Extensible: false},
	"validate-status-code":               {Tier: "B", ApigeeTarget: "OASValidation", Extensible: false},
	"find-and-replace":                   {Tier: "B", ApigeeTarget: "AssignMessage", Extensible: true},
	"forward-request":                    {Tier: "B", ApigeeTarget: "HTTPTargetConnection", Extensible: false},
	"trace":                              {Tier: "B", ApigeeTarget: "TraceCapture", Extensible: true},
	"emit-metric":                        {Tier: "B", ApigeeTarget: "DataCapture", Extensible: true},
	"log-to-eventhub":                    {Tier: "B", ApigeeTarget: "PublishMessage", Extensible: false},
	"redirect-content-urls":              {Tier: "B", ApigeeTarget: "AssignMessage", Extensible: true},
	"jsonp":                              {Tier: "B", ApigeeTarget: "AssignMessage", Extensible: true},
	"validate-client-certificate":        {Tier: "B", ApigeeTarget: "AssertCondition", Extensible: false},
	"validate-azure-ad-token":            {Tier: "B", ApigeeTarget: "VerifyJWT", Extensible: false},
	"validate-graphql-request":           {Tier: "B", ApigeeTarget: "GraphQL", Extensible: false},
	"cache-lookup-value":                 {Tier: "B", ApigeeTarget: "LookupCache", Extensible: true},
	"cache-store-value":                  {Tier: "B", ApigeeTarget: "PopulateCache", Extensible: true},
	"proxy":                              {Tier: "B", ApigeeTarget: "ForwardProxy", Extensible: false},
	"azure-openai-token-limit":           {Tier: "B", ApigeeTarget: "LLMTokenQuota", Extensible: true},
	"llm-token-limit":                    {Tier: "B", ApigeeTarget: "LLMTokenQuota", Extensible: true},
	"azure-openai-semantic-cache-lookup": {Tier: "B", ApigeeTarget: "SemanticCacheLookup", Extensible: true},
	"azure-openai-semantic-cache-store":  {Tier: "B", ApigeeTarget: "SemanticCachePopulate", Extensible: true},
	"llm-semantic-cache-lookup":          {Tier: "B", ApigeeTarget: "SemanticCacheLookup", Extensible: true},
	"llm-semantic-cache-store":           {Tier: "B", ApigeeTarget: "SemanticCachePopulate", Extensible: true},
	"llm-content-safety":                 {Tier: "B", ApigeeTarget: "SanitizeUserPrompt", Extensible: true},
	"azure-openai-emit-token-metric":     {Tier: "B", ApigeeTarget: "DataCapture", Extensible: true},
	"llm-emit-token-metric":              {Tier: "B", ApigeeTarget: "DataCapture", Extensible: true},

	// Tier C: Non-translatable / manual re-architecture
	"get-authorization-context": {Tier: "C", Extensible: true},
	"limit-concurrency":         {Tier: "C", Extensible: true},
	"invoke-dapr-binding":       {Tier: "C", Extensible: true},
	"azure-ai-content-safety":   {Tier: "C", Extensible: true},
	"validate-odata-request":    {Tier: "C", Extensible: true},
	"cross-domain":              {Tier: "C", Extensible: false},
}

var (
	csharpExprRe    = regexp.MustCompile(`@(\(|\{)`)
	complexCSharpRe = regexp.MustCompile(`\b(System\.Security\.Cryptography|JObject|JArray|JToken|XDocument|XElement|Select\(|Where\(|Aggregate\(|OrderBy\(|GroupBy\(|Regex\.|for\s*\(|foreach\s*\(|while\s*\()`)
	liquidLoopRe    = regexp.MustCompile(`\{%-?\s*(for|if|unless|case)\b`)
	proxySlugRe     = regexp.MustCompile(`[^a-zA-Z0-9._-]+`)
)

type xmlNode struct {
	name     string
	attrs    map[string]string
	text     string
	children []*xmlNode
}

// Run evaluates an Inventory and returns a deterministic AssessmentReport.
func Run(inv *model.Inventory) (*model.AssessmentReport, error) {
	rep := &model.AssessmentReport{
		SchemaVersion:            model.SchemaVersion,
		GeneratedAt:              time.Now().UTC(),
		ServiceName:              inv.Service.Name,
		ValidatedAgainstLiveAPIM: inv.ValidatedAgainstLiveAPIM,
		Summary: model.AssessmentCounts{
			TotalAPIs:       len(inv.APIs),
			Workspaces:      len(inv.Workspaces),
			PolicyFragments: len(inv.PolicyFragments),
			Products:        len(inv.Products),
			Subscriptions:   len(inv.Subscriptions),
			Redactions:      inv.RedactionCount,
		},
	}
	if !inv.ValidatedAgainstLiveAPIM {
		rep.Watermark = model.OfflineWatermark
	}
	rep.Warnings = append(rep.Warnings, inv.Warnings...)

	// Index fragments, workspaces, products.
	frags := map[string]*xmlNode{}
	for _, pf := range inv.PolicyFragments {
		root, err := parsePolicyTree(pf.XML)
		if err != nil {
			rep.Warnings = append(rep.Warnings, model.Warning{
				Code:      "FRAG-PARSE",
				Severity:  "WARN",
				Subject:   "fragment:" + pf.ID,
				Message:   fmt.Sprintf("Could not parse policy fragment %q: %v", pf.ID, err),
				DocAnchor: "docs/reference/edge-cases.md#fragments",
			})
			continue
		}
		frags[scopedKey(pf.Workspace, pf.ID)] = root
	}
	wsPolicies := map[string]*xmlNode{}
	for _, ws := range inv.Workspaces {
		if ws.Policy != nil {
			if root, err := parsePolicyTree(ws.Policy.XML); err == nil {
				wsPolicies[ws.ID] = root
			}
		}
	}
	prodPolicies := map[string]*xmlNode{}
	for _, p := range inv.Products {
		if p.Policy != nil {
			if root, err := parsePolicyTree(p.Policy.XML); err == nil {
				prodPolicies[scopedKey(p.Workspace, p.ID)] = root
			}
		}
	}
	var globalRoot *xmlNode
	if inv.GlobalPolicy != nil {
		if root, err := parsePolicyTree(inv.GlobalPolicy.XML); err == nil {
			globalRoot = root
		}
	}

	// Track basepath case-folding collisions and Flow Hook eligibility.
	basePathsByLower := map[string][]string{}
	anyBaseOmitOrReorder := false

	for _, api := range inv.APIs {
		aa := assessAPI(api, globalRoot, wsPolicies[api.Workspace], prodPolicies, frags, &rep.Warnings)
		rep.APIs = append(rep.APIs, aa)
		if aa.BaseOmitted || aa.BaseReordered {
			anyBaseOmitOrReorder = true
		}
		switch aa.Tier {
		case 1:
			rep.Summary.Tier1Green++
		case 2:
			rep.Summary.Tier2Yellow++
		case 3:
			rep.Summary.Tier3Orange++
		case 4:
			rep.Summary.Tier4Red++
		}
		if aa.Metering == "Standard" {
			rep.Summary.StandardEligible++
		} else {
			rep.Summary.ExtensibleRequired++
		}
		lower := strings.ToLower(aa.BasePath)
		basePathsByLower[lower] = append(basePathsByLower[lower], aa.TargetProxyName+" ("+aa.BasePath+")")

		if api.Path == "" {
			rep.Warnings = append(rep.Warnings, model.Warning{
				Code:      "ROUTE-EMPTY-PATH",
				Severity:  "WARN",
				Subject:   "api:" + api.ID,
				Message:   fmt.Sprintf("API %q uses an empty root path; assign a distinct BasePath or separate Environment Group to avoid shadowing.", api.ID),
				DocAnchor: "docs/reference/edge-cases.md#basepath",
			})
		}
		if api.Spec != nil && api.Spec.IsYAML && api.Spec.IsOpenAPI31 && api.Spec.SizeBytes > apigeeYAML31MaxBytes {
			rep.Warnings = append(rep.Warnings, model.Warning{
				Code:      "SPEC-OAS31-YAML-SIZE",
				Severity:  "ERROR",
				Subject:   "api:" + api.ID,
				Message:   fmt.Sprintf("YAML OpenAPI 3.1 spec for %q is %d bytes (exceeds Apigee 3 MiB limit); convert to JSON (15 MiB limit).", api.ID, api.Spec.SizeBytes),
				DocAnchor: "docs/reference/edge-cases.md#openapi-31",
			})
		}
		if len(api.Operations) > apigeeMaxFlowsPerProxy {
			rep.Warnings = append(rep.Warnings, model.Warning{
				Code:      "LIM-FLOWS",
				Severity:  "ERROR",
				Subject:   "api:" + api.ID,
				Message:   fmt.Sprintf("API %q has %d operations (exceeds 200 flows/proxy limit); split across multiple proxies.", api.ID, len(api.Operations)),
				DocAnchor: "docs/reference/edge-cases.md#limits",
			})
		}
		if aa.SelfHostedOnly {
			rep.Warnings = append(rep.Warnings, model.Warning{
				Code:      "GW-SELF-HOSTED-ONLY",
				Severity:  "WARN",
				Subject:   "api:" + api.ID,
				Message:   fmt.Sprintf("API %q is marked self-hosted-only; evaluate Apigee Hybrid or cross-cloud connectivity and use CLI hub sync for API hub registration.", api.ID),
				DocAnchor: "docs/reference/edge-cases.md#self-hosted",
			})
		}
	}

	// BasePath case-folding collisions (APIM is case-insensitive; Apigee BasePath is case-sensitive and unique per EnvGroup).
	var collisionKeys []string
	for k, list := range basePathsByLower {
		if len(list) > 1 {
			collisionKeys = append(collisionKeys, k)
		}
	}
	sort.Strings(collisionKeys)
	for _, k := range collisionKeys {
		list := basePathsByLower[k]
		sort.Strings(list)
		rep.Warnings = append(rep.Warnings, model.Warning{
			Code:      "ROUTE-BASEPATH-COLLISION",
			Severity:  "ERROR",
			Subject:   k,
			Message:   fmt.Sprintf("Multiple APIs map to the same case-folded basepath %q: %s. Apigee routes case-sensitively and rejects duplicate BasePaths in an Environment Group.", k, strings.Join(list, ", ")),
			DocAnchor: "docs/reference/edge-cases.md#basepath",
		})
	}

	// Environment-level metering analysis.
	globalHasExt := nodeHasExtensible(globalRoot)
	rep.EnvMetering.GlobalPolicyHasExtensible = globalHasExt
	if globalRoot != nil && !anyBaseOmitOrReorder && rep.Summary.StandardEligible == 0 && len(inv.Workspaces) == 0 {
		rep.EnvMetering.FlowHookRecommended = true
		rep.EnvMetering.Notes = "Global policy has no <base/> bypasses and all proxies are already Extensible; safe candidate for environment Flow Hooks."
	} else if globalRoot != nil {
		rep.EnvMetering.FlowHookRecommended = false
		rep.EnvMetering.Notes = "Do not blindly promote Global policy to a Flow Hook: attaching any Flow Hook marks every proxy in the environment as Extensible (5x call metering) and cannot be skipped where <base/> is omitted. Inline into proxies or isolate Standard anonymous proxies in a Flow-Hook-free environment."
		if rep.Summary.StandardEligible > 0 {
			rep.Warnings = append(rep.Warnings, model.Warning{
				Code:      "COST-FLOWHOOK-MIX",
				Severity:  "WARN",
				Message:   fmt.Sprintf("%d API(s) are eligible for Standard metering, while a Global policy exists. Isolate Standard proxies in a Flow-Hook-free environment to avoid 5x Extensible metering.", rep.Summary.StandardEligible),
				DocAnchor: "docs/reference/edge-cases.md#standard-vs-extensible",
			})
		}
	}

	// Subscription & named-value JIT warnings.
	for _, sub := range inv.Subscriptions {
		if sub.IsMaster {
			rep.Warnings = append(rep.Warnings, model.Warning{
				Code:      "SEC-MASTER-SUB",
				Severity:  "WARN",
				Subject:   "subscription:" + sub.ID,
				Message:   "Built-in all-access 'master' subscription detected; exclude from migration and replace with scoped API Products.",
				DocAnchor: "docs/security-and-keys.md#special-case-keys",
			})
		}
		if sub.InvalidKeyDetected {
			rep.Warnings = append(rep.Warnings, model.Warning{
				Code:      "KEY-INVALID-CHARS",
				Severity:  "ERROR",
				Subject:   "subscription:" + sub.ID,
				Message:   fmt.Sprintf("Subscription %q contains characters outside Apigee's allowed [A-Za-z0-9_-] key syntax; rotate before cutover or use the hashed-key reference pattern.", sub.ID),
				DocAnchor: "docs/security-and-keys.md#key-migration-modes",
			})
		}
	}
	for _, nv := range inv.NamedValues {
		if nv.HasExpression {
			rep.Warnings = append(rep.Warnings, model.Warning{
				Code:      "NV-EXPRESSION",
				Severity:  "WARN",
				Subject:   "namedValue:" + nv.ID,
				Message:   fmt.Sprintf("Named value %q contains a C# expression; Apigee KVMs and Property Sets do not evaluate expressions dynamically.", nv.DisplayName),
				DocAnchor: "docs/reference/edge-cases.md#named-values",
			})
		}
	}

	// Capacity checks (emit warnings only when exceeded/near).
	pdus1Env := len(inv.APIs) + len(inv.PolicyFragments)
	pduStatus := "OK"
	if pdus1Env > apigeeMaxPDUsInstance {
		pduStatus = "EXCEEDED"
	} else if pdus1Env > apigeeWarnPDUsInstance {
		pduStatus = "WARN"
	}
	rep.CapacityChecks = []model.CapacityCheck{
		{Metric: "PDUs per instance (1 env estimate)", Observed: pdus1Env, Limit: apigeeMaxPDUsInstance, Status: pduStatus, Note: "Multiply by attached environments per instance; shard above 4,500."},
		{Metric: "Shared Flows per env (if 1:1 fragments)", Observed: len(inv.PolicyFragments), Limit: apigeeMaxSharedFlowsEnv, Status: capStatus(len(inv.PolicyFragments), apigeeMaxSharedFlowsEnv), Note: "PAYG docs list 75/env; inline fragments if needed."},
		{Metric: "Apigee Spaces per org (vs. APIM workspaces)", Observed: len(inv.Workspaces), Limit: apigeeMaxSpaces, Status: capStatus(len(inv.Workspaces), apigeeMaxSpaces), Note: "APIM Premium allows up to 30 workspaces; split across orgs above 20."},
	}
	for _, cc := range rep.CapacityChecks {
		if cc.Status != "OK" {
			rep.Warnings = append(rep.Warnings, model.Warning{
				Code:      "CAP-LIMIT",
				Severity:  map[bool]string{true: "ERROR", false: "WARN"}[cc.Status == "EXCEEDED"],
				Subject:   cc.Metric,
				Message:   fmt.Sprintf("%s: observed %d vs. limit %d. %s", cc.Metric, cc.Observed, cc.Limit, cc.Note),
				DocAnchor: "docs/networking-and-tenancy.md#tenancy-and-limits",
			})
		}
	}

	return rep, nil
}

func assessAPI(api model.API, globalRoot, wsRoot *xmlNode, prodPolicies, frags map[string]*xmlNode, warnings *[]model.Warning) model.APIAssessment {
	basePath := "/" + strings.TrimLeft(strings.TrimSpace(api.Path), "/")
	targetName := TargetProxyName(api.Workspace, api.ID)
	aa := model.APIAssessment{
		ID:              api.ID,
		Workspace:       api.Workspace,
		DisplayName:     api.DisplayName,
		TargetProxyName: targetName,
		BasePath:        basePath,
		Metering:        "Standard",
	}

	// Self-hosted-only check.
	onManaged := false
	for _, g := range api.Gateways {
		if strings.EqualFold(g, "managed") {
			onManaged = true
			break
		}
	}
	if !onManaged && len(api.Gateways) > 0 {
		aa.SelfHostedOnly = true
	}

	// Subscription keys and API Products require Extensible proxies.
	if api.SubscriptionRequired || len(api.Products) > 0 {
		aa.Metering = "Extensible"
		aa.MeteringReasons = append(aa.MeteringReasons, "subscription/API Product requires VerifyAPIKey (Extensible)")
	}

	// Build parent chain: global -> workspace -> first product policy (flag multi-product divergence).
	var prodRoot *xmlNode
	prodPolicyCount := 0
	for _, pid := range api.Products {
		if pr, ok := prodPolicies[scopedKey(api.Workspace, pid)]; ok {
			prodPolicyCount++
			if prodRoot == nil {
				prodRoot = pr
			}
		}
	}
	if prodPolicyCount > 0 {
		aa.Score += 3
		aa.ScoreReasons = append(aa.ScoreReasons, "+3 product-scoped policy attached")
	}

	var apiRoot *xmlNode
	if api.Policy != nil {
		if r, err := parsePolicyTree(api.Policy.XML); err == nil {
			apiRoot = r
		}
	}

	// Resolve effective nodes across inbound, backend, outbound, on-error.
	chain := []*xmlNode{globalRoot, wsRoot, prodRoot, apiRoot}
	var effective []*xmlNode
	for _, sec := range []string{"inbound", "backend", "outbound", "on-error"} {
		var cur []*xmlNode
		for idx, scopeRoot := range chain {
			if scopeRoot == nil {
				continue
			}
			secNode := findChild(scopeRoot, sec)
			if secNode == nil {
				continue
			}
			hasParent := len(cur) > 0 && idx > 0
			baseIdx := -1
			for ci, ch := range secNode.children {
				if ch.name == "base" {
					baseIdx = ci
					break
				}
			}
			if hasParent {
				if baseIdx < 0 {
					aa.BaseOmitted = true
				} else if baseIdx > 0 {
					aa.BaseReordered = true
				}
			}
			var merged []*xmlNode
			for _, ch := range secNode.children {
				if ch.name == "base" {
					merged = append(merged, cur...)
					continue
				}
				merged = append(merged, ch)
			}
			cur = merged
		}
		expanded := expandFragments(cur, api.Workspace, frags, map[string]bool{}, 0, &aa, warnings)
		effective = append(effective, expanded...)
	}

	// Also inspect operation-level policies.
	for _, op := range api.Operations {
		if op.Policy == nil {
			continue
		}
		if r, err := parsePolicyTree(op.Policy.XML); err == nil {
			for _, sec := range []string{"inbound", "backend", "outbound", "on-error"} {
				if sn := findChild(r, sec); sn != nil {
					if findChild(sn, "base") == nil && len(sn.children) > 0 {
						aa.BaseOmitted = true
					}
					expanded := expandFragments(sn.children, api.Workspace, frags, map[string]bool{}, 0, &aa, warnings)
					effective = append(effective, expanded...)
				}
			}
		}
	}

	aa.FlattenedStepCount = len(effective)
	if aa.BaseOmitted || aa.BaseReordered {
		aa.Score += 4
		aa.ScoreReasons = append(aa.ScoreReasons, "+4 <base/> omitted or reordered")
	}
	if aa.FlattenedStepCount > 30 {
		aa.Score += 3
		aa.ScoreReasons = append(aa.ScoreReasons, "+3 flattened step count > 30")
	}
	if strings.EqualFold(api.VersioningScheme, "Query") || strings.EqualFold(api.VersioningScheme, "Header") {
		aa.Score += 4
		aa.ScoreReasons = append(aa.ScoreReasons, "+4 "+api.VersioningScheme+" versioning requires router proxy")
	}

	seenPolicies := map[string]bool{}
	seenTierB := map[string]bool{}
	unsupported := map[string]bool{}
	simpleCSharp := 0
	procCSharp := 0
	liquidLoops := 0
	hasStreamingOrLLM := false
	hasMTLS := false
	hasMI := false
	hasCondRate := false
	autoTier4 := false

	// Inspect raw XML and flattened nodes.
	var walk func(n *xmlNode)
	walk = func(n *xmlNode) {
		if n == nil {
			return
		}
		name := n.name
		if name != "base" && name != "when" && name != "otherwise" && name != "value" &&
			name != "allowed-origins" && name != "origin" && name != "allowed-methods" && name != "method" &&
			name != "allowed-headers" && name != "header" && name != "openid-config" && name != "audiences" &&
			name != "audience" && name != "issuers" && name != "issuer" && name != "issuer-signing-keys" &&
			name != "key" && name != "required-claims" && name != "claim" && name != "set-url" &&
			name != "set-method" && name != "set-body" && name != "address" && name != "address-range" {
			if rule, ok := PolicyRegistry[name]; ok {
				seenPolicies[name] = true
				if rule.Extensible && aa.Metering != "Extensible" {
					aa.Metering = "Extensible"
					aa.MeteringReasons = append(aa.MeteringReasons, name+" -> "+rule.ApigeeTarget)
				}
				switch rule.Tier {
				case "B":
					seenTierB[name] = true
				case "C":
					autoTier4 = true
					unsupported[name] = true
					aa.Blockers = append(aa.Blockers, "Tier C policy: "+name)
				}
			}
		}
		if name == "set-body" {
			seenPolicies[name] = true
			seenTierB[name] = true
			aa.Metering = "Extensible"
			if strings.EqualFold(n.attrs["template"], "liquid") && liquidLoopRe.MatchString(n.text) {
				liquidLoops++
			}
		}
		if name == "forward-request" && (strings.EqualFold(n.attrs["buffer-request-body"], "false") || strings.EqualFold(n.attrs["buffer-response"], "false")) {
			hasStreamingOrLLM = true
		}
		if strings.HasPrefix(name, "llm-") || strings.HasPrefix(name, "azure-openai-") {
			hasStreamingOrLLM = true
		}
		if name == "validate-client-certificate" {
			hasMTLS = true
		}
		if name == "authentication-managed-identity" {
			hasMI = true
		}
		if (strings.HasPrefix(name, "rate-limit") || strings.HasPrefix(name, "quota")) &&
			(n.attrs["increment-condition"] != "" || n.attrs["bandwidth"] != "" || n.attrs["bandwidth-kb"] != "") {
			hasCondRate = true
		}
		if (name == "cache-lookup-value" || name == "cache-store-value") &&
			(strings.EqualFold(n.attrs["caching-type"], "external") || strings.EqualFold(n.attrs["caching-type"], "prefer-external")) {
			autoTier4 = true
			aa.Blockers = append(aa.Blockers, "External Redis cache policy ("+name+")")
		}

		// Inspect C# expressions in attributes and text.
		checkExpr := func(s string) {
			if !csharpExprRe.MatchString(s) {
				return
			}
			if complexCSharpRe.MatchString(s) {
				autoTier4 = true
				aa.Blockers = append(aa.Blockers, "Complex C# expression (LINQ/crypto/JObject/XDocument/Regex/loop)")
			} else if strings.Contains(s, "@{") {
				procCSharp++
			} else {
				simpleCSharp++
			}
		}
		checkExpr(n.text)
		for _, v := range n.attrs {
			checkExpr(v)
		}
		for _, ch := range n.children {
			walk(ch)
		}
	}
	for _, n := range effective {
		walk(n)
	}

	if len(seenTierB) > 0 {
		pts := 2 * len(seenTierB)
		aa.Score += pts
		aa.ScoreReasons = append(aa.ScoreReasons, fmt.Sprintf("+%d %d unique Tier B policy type(s)", pts, len(seenTierB)))
	}
	if simpleCSharp > 0 {
		pts := min((simpleCSharp+4)/5, 4)
		aa.Score += pts
		aa.ScoreReasons = append(aa.ScoreReasons, fmt.Sprintf("+%d %d inline C# expression(s)", pts, simpleCSharp))
	}
	if procCSharp > 0 {
		pts := min(procCSharp*3, 12)
		aa.Score += pts
		aa.ScoreReasons = append(aa.ScoreReasons, fmt.Sprintf("+%d %d procedural C# block(s)", pts, procCSharp))
	}
	if liquidLoops > 0 {
		pts := min(liquidLoops*4, 12)
		aa.Score += pts
		aa.ScoreReasons = append(aa.ScoreReasons, fmt.Sprintf("+%d %d Liquid template loop/branch(es)", pts, liquidLoops))
	}
	if hasCondRate {
		aa.Score += 3
		aa.ScoreReasons = append(aa.ScoreReasons, "+3 conditional/bandwidth rate-limit or quota")
	}
	if hasStreamingOrLLM {
		aa.Score += 4
		aa.ScoreReasons = append(aa.ScoreReasons, "+4 streaming, SSE, or LLM policy")
	}
	if hasMTLS {
		aa.Score += 4
		aa.ScoreReasons = append(aa.ScoreReasons, "+4 northbound mTLS client-certificate validation")
	}
	if hasMI {
		aa.Score += 5
		aa.ScoreReasons = append(aa.ScoreReasons, "+5 managed identity outbound auth")
	}

	// API-level Tier C triggers.
	if api.IsSOAPToREST {
		autoTier4 = true
		aa.Blockers = append(aa.Blockers, "SOAP-to-REST auto-conversion requires manual rewrite")
	}
	if api.IsSyntheticGraphQL {
		autoTier4 = true
		aa.Blockers = append(aa.Blockers, "Synthetic GraphQL requires external GraphQL server")
	}
	if api.EstimatedMaxPayloadMB > apigeeBufferedPayloadMB {
		autoTier4 = true
		aa.Blockers = append(aa.Blockers, fmt.Sprintf("Buffered payload %.1f MB exceeds Apigee X 30 MB limit", api.EstimatedMaxPayloadMB))
	}

	aa.DetectedPolicies = sortedKeys(seenPolicies)
	aa.UnsupportedPolicies = sortedKeys(unsupported)
	aa.Blockers = dedupeStrings(aa.Blockers)

	switch {
	case autoTier4:
		aa.Tier, aa.TierLabel, aa.Wave = 4, "Red", 4
	case aa.Score >= 13:
		aa.Tier, aa.TierLabel, aa.Wave = 3, "Orange", 3
	case aa.Score >= 5:
		aa.Tier, aa.TierLabel, aa.Wave = 2, "Yellow", 2
	default:
		aa.Tier, aa.TierLabel, aa.Wave = 1, "Green", 1
	}
	return aa
}

func expandFragments(nodes []*xmlNode, workspace string, frags map[string]*xmlNode, visiting map[string]bool, depth int, aa *model.APIAssessment, warnings *[]model.Warning) []*xmlNode {
	if depth > maxFragmentDepth {
		aa.Blockers = append(aa.Blockers, "Policy fragment nesting exceeded max depth")
		return nil
	}
	var out []*xmlNode
	for _, n := range nodes {
		if len(out) >= maxResolvedNodes {
			break
		}
		if n.name == "include-fragment" {
			fid := n.attrs["fragment-id"]
			key := scopedKey(workspace, fid)
			if visiting[key] {
				aa.Blockers = append(aa.Blockers, "Cyclic policy fragment reference: "+fid)
				*warnings = append(*warnings, model.Warning{
					Code:      "FRAG-CYCLE",
					Severity:  "ERROR",
					Subject:   "api:" + aa.ID,
					Message:   fmt.Sprintf("Cyclic <include-fragment fragment-id=%q/> detected.", fid),
					DocAnchor: "docs/reference/edge-cases.md#fragments",
				})
				continue
			}
			frag, ok := frags[key]
			if !ok {
				frag, ok = frags[scopedKey("", fid)]
			}
			if !ok {
				continue
			}
			visiting[key] = true
			out = append(out, expandFragments(frag.children, workspace, frags, visiting, depth+1, aa, warnings)...)
			delete(visiting, key)
			continue
		}
		out = append(out, n)
	}
	return out
}

func parsePolicyTree(raw string) (*xmlNode, error) {
	dec := xml.NewDecoder(strings.NewReader(raw))
	var stack []*xmlNode
	var root *xmlNode
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			attrs := make(map[string]string, len(t.Attr))
			for _, a := range t.Attr {
				attrs[strings.ToLower(a.Name.Local)] = a.Value
			}
			node := &xmlNode{name: strings.ToLower(t.Name.Local), attrs: attrs}
			if len(stack) == 0 {
				root = node
			} else {
				parent := stack[len(stack)-1]
				parent.children = append(parent.children, node)
			}
			stack = append(stack, node)
		case xml.CharData:
			if len(stack) > 0 {
				stack[len(stack)-1].text += string(t)
			}
		case xml.EndElement:
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		}
	}
	return root, nil
}

func findChild(n *xmlNode, name string) *xmlNode {
	if n == nil {
		return nil
	}
	for _, ch := range n.children {
		if ch.name == name {
			return ch
		}
	}
	return nil
}

func nodeHasExtensible(n *xmlNode) bool {
	if n == nil {
		return false
	}
	if r, ok := PolicyRegistry[n.name]; ok && r.Extensible {
		return true
	}
	for _, ch := range n.children {
		if nodeHasExtensible(ch) {
			return true
		}
	}
	return false
}

// TargetProxyName returns a normalized Apigee proxy name for an APIM API.
func TargetProxyName(workspace, id string) string {
	raw := id
	if workspace != "" {
		raw = workspace + "-" + id
	}
	slug := strings.Trim(proxySlugRe.ReplaceAllString(strings.ToLower(raw), "-"), "-")
	if slug == "" {
		return "api"
	}
	return slug
}

func scopedKey(workspace, id string) string {
	return workspace + "\x00" + id
}

func capStatus(obs, limit int) string {
	if obs > limit {
		return "EXCEEDED"
	}
	if obs*4 >= limit*3 && limit > 0 {
		return "WARN"
	}
	return "OK"
}

func sortedKeys(m map[string]bool) []string {
	if len(m) == 0 {
		return nil
	}
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func dedupeStrings(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// WriteOutputs writes assessment.json, report.md, and apis.csv into outDir.
func WriteOutputs(outDir string, rep *model.AssessmentReport) error {
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}
	jb, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(outDir, "assessment.json"), jb, 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(outDir, "report.md"), []byte(RenderMarkdown(rep)), 0o644); err != nil {
		return err
	}
	return writeCSV(filepath.Join(outDir, "apis.csv"), rep)
}

// RenderMarkdown formats an executive Markdown assessment report.
func RenderMarkdown(rep *model.AssessmentReport) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Migration Assessment: %s\n\n", rep.ServiceName)
	if rep.Watermark != "" {
		fmt.Fprintf(&b, "> **%s** - Generated from an offline export or fixture.\n\n", rep.Watermark)
	}
	fmt.Fprintf(&b, "Generated: %s\n\n", rep.GeneratedAt.Format(time.RFC3339))

	s := rep.Summary
	b.WriteString("## Summary\n\n")
	b.WriteString("| Metric | Count |\n| :--- | ---: |\n")
	fmt.Fprintf(&b, "| Total APIs | %d |\n", s.TotalAPIs)
	fmt.Fprintf(&b, "| Tier 1 (Green) | %d |\n", s.Tier1Green)
	fmt.Fprintf(&b, "| Tier 2 (Yellow) | %d |\n", s.Tier2Yellow)
	fmt.Fprintf(&b, "| Tier 3 (Orange) | %d |\n", s.Tier3Orange)
	fmt.Fprintf(&b, "| Tier 4 (Red) | %d |\n", s.Tier4Red)
	fmt.Fprintf(&b, "| Standard-eligible APIs | %d |\n", s.StandardEligible)
	fmt.Fprintf(&b, "| Extensible-required APIs | %d |\n", s.ExtensibleRequired)
	fmt.Fprintf(&b, "| Workspaces | %d |\n", s.Workspaces)
	fmt.Fprintf(&b, "| Policy Fragments | %d |\n", s.PolicyFragments)
	fmt.Fprintf(&b, "| Secret/Literal Redactions | %d |\n\n", s.Redactions)

	b.WriteString("## Capacity Checks\n\n")
	b.WriteString("| Metric | Observed | Limit | Status | Note |\n| :--- | ---: | ---: | :--- | :--- |\n")
	for _, cc := range rep.CapacityChecks {
		fmt.Fprintf(&b, "| %s | %d | %d | %s | %s |\n", cc.Metric, cc.Observed, cc.Limit, cc.Status, cc.Note)
	}
	b.WriteByte('\n')

	if rep.EnvMetering.Notes != "" {
		fmt.Fprintf(&b, "## Environment Metering\n\n%s\n\n", rep.EnvMetering.Notes)
	}

	b.WriteString("## API Inventory\n\n")
	b.WriteString("| API | Workspace | Target Proxy | BasePath | Tier | Score | Wave | Metering | Blockers |\n| :--- | :--- | :--- | :--- | :--- | ---: | ---: | :--- | :--- |\n")
	for _, a := range rep.APIs {
		blockers := strings.Join(a.Blockers, "; ")
		fmt.Fprintf(&b, "| %s | %s | `%s` | `%s` | %d (%s) | %d | %d | %s | %s |\n",
			a.DisplayName, a.Workspace, a.TargetProxyName, a.BasePath, a.Tier, a.TierLabel, a.Score, a.Wave, a.Metering, blockers)
	}
	b.WriteByte('\n')

	if len(rep.Warnings) > 0 {
		b.WriteString("## Triggered Warnings\n\n")
		for _, w := range rep.Warnings {
			ref := ""
			if w.DocAnchor != "" {
				ref = fmt.Sprintf(" (see `%s`)", w.DocAnchor)
			}
			subj := ""
			if w.Subject != "" {
				subj = " [" + w.Subject + "]"
			}
			fmt.Fprintf(&b, "- **%s %s**%s: %s%s\n", w.Severity, w.Code, subj, w.Message, ref)
		}
	}
	return b.String()
}

func writeCSV(path string, rep *model.AssessmentReport) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	w := csv.NewWriter(f)
	_ = w.Write([]string{"api_id", "workspace", "display_name", "target_proxy", "base_path", "tier", "tier_label", "score", "wave", "metering", "steps", "blockers"})
	for _, a := range rep.APIs {
		_ = w.Write([]string{
			a.ID, a.Workspace, a.DisplayName, a.TargetProxyName, a.BasePath,
			strconv.Itoa(a.Tier), a.TierLabel, strconv.Itoa(a.Score), strconv.Itoa(a.Wave),
			a.Metering, strconv.Itoa(a.FlattenedStepCount), strings.Join(a.Blockers, "; "),
		})
	}
	w.Flush()
	return w.Error()
}
