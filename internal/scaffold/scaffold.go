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

// Package scaffold generates Native Apigee XML bundles (apiproxy/ and
// sharedflowbundle/) from an extracted Inventory, translating common Tier A
// policies and inserting explicit TODO markers for everything else.
package scaffold

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/ra2085/apim-to-apigee-migration/internal/assess"
	"github.com/ra2085/apim-to-apigee-migration/internal/model"
)

// Options controls bundle generation.
type Options struct {
	InventoryDir            string
	OutDir                  string
	AllowInsecureCORSWaiver bool
}

// Result summarizes generated proxy and shared flow directories.
type Result struct {
	Proxies     []string `json:"proxies"`
	SharedFlows []string `json:"sharedFlows,omitempty"`
	Warnings    []string `json:"warnings,omitempty"`
}

type elem struct {
	name     string
	attrs    map[string]string
	text     string
	children []*elem
}

var nameSanRe = regexp.MustCompile(`[^A-Za-z0-9_-]+`)

// Run scaffolds Native Apigee XML bundles into opts.OutDir.
func Run(inv *model.Inventory, rep *model.AssessmentReport, opts Options) (*Result, error) {
	if err := os.MkdirAll(opts.OutDir, 0o755); err != nil {
		return nil, err
	}
	res := &Result{}
	assessByID := map[string]model.APIAssessment{}
	if rep != nil {
		for _, a := range rep.APIs {
			assessByID[a.Workspace+"\x00"+a.ID] = a
		}
	}

	// Build backend URL lookup.
	backends := map[string]string{}
	for _, b := range inv.Backends {
		if b.URL != "" {
			backends[b.ID] = b.URL
		}
	}

	// Track emitted basepaths to avoid silent collisions inside a single batch.
	for _, api := range inv.APIs {
		proxyName := assess.TargetProxyName(api.Workspace, api.ID)
		if aa, ok := assessByID[api.Workspace+"\x00"+api.ID]; ok {
			proxyName = aa.TargetProxyName
		}
		if err := scaffoldAPI(api, proxyName, backends, opts); err != nil {
			return nil, fmt.Errorf("scaffold api %s: %w", api.ID, err)
		}
		res.Proxies = append(res.Proxies, proxyName)
	}

	// Scaffold policy fragments as sharedflowbundle/ stubs when count <= 150.
	if len(inv.PolicyFragments) > 0 && len(inv.PolicyFragments) <= 150 {
		sfRoot := filepath.Join(opts.OutDir, "sharedflows")
		for _, pf := range inv.PolicyFragments {
			sfName := sanitizePolicyName("sf-" + pf.ID)
			if err := scaffoldSharedFlowStub(sfRoot, sfName, pf); err != nil {
				return nil, fmt.Errorf("scaffold shared flow %s: %w", pf.ID, err)
			}
			res.SharedFlows = append(res.SharedFlows, sfName)
		}
	} else if len(inv.PolicyFragments) > 150 {
		res.Warnings = append(res.Warnings, fmt.Sprintf("Skipped generating %d Shared Flow stubs (exceeds 150/env limit); inline fragments instead.", len(inv.PolicyFragments)))
	}
	return res, nil
}

func scaffoldAPI(api model.API, proxyName string, backends map[string]string, opts Options) error {
	baseDir := filepath.Join(opts.OutDir, proxyName, "apiproxy")
	for _, sub := range []string{"proxies", "targets", "policies"} {
		if err := os.MkdirAll(filepath.Join(baseDir, sub), 0o755); err != nil {
			return err
		}
	}

	policies := map[string]string{}
	var preReqSteps []string
	var postRespSteps []string
	var targetReqSteps []string
	var todoComments []string
	var proxyFaultRules []string

	isMock := false
	hasQuota403 := false
	hasCORS := false
	targetURL := api.ServiceURL
	if targetURL == "" {
		targetURL = "https://backend.example.invalid"
	}
	hasRewrite := false
	failOnError := false
	timeoutMs := 55000

	// Sanitized default fault response policy (AssignMessage, NEVER RaiseFault).
	policies["AM-DefaultFault"] = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<AssignMessage name="AM-DefaultFault">
  <DisplayName>AM-DefaultFault</DisplayName>
  <Set>
    <Headers>
      <Header name="Content-Type">application/json</Header>
    </Headers>
    <Payload contentType="application/json">{"statusCode": {error.status.code}, "message": "Request failed."}</Payload>
  </Set>
  <IgnoreUnresolvedVariables>true</IgnoreUnresolvedVariables>
  <AssignTo createNew="false" transport="http" type="response"/>
</AssignMessage>
`

	// Subscription key enforcement (coalesce header + query into private.*).
	if api.SubscriptionRequired {
		hdr := api.SubscriptionKeyHeaderName
		if hdr == "" {
			hdr = "Ocp-Apim-Subscription-Key"
		}
		qry := api.SubscriptionKeyQueryName
		if qry == "" {
			qry = "subscription-key"
		}
		policies["AM-ExtractSubscriptionKey"] = fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<AssignMessage name="AM-ExtractSubscriptionKey">
  <DisplayName>AM-ExtractSubscriptionKey</DisplayName>
  <AssignVariable>
    <Name>private.apim.subscription_key</Name>
    <Template>{firstnonnull(request.header.%s,request.queryparam.%s,'')}</Template>
  </AssignVariable>
  <IgnoreUnresolvedVariables>true</IgnoreUnresolvedVariables>
</AssignMessage>
`, xmlEscapeAttr(hdr), xmlEscapeAttr(qry))

		policies["VAK-SubscriptionKey"] = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<VerifyAPIKey name="VAK-SubscriptionKey" continueOnError="false">
  <DisplayName>VAK-SubscriptionKey</DisplayName>
  <APIKey ref="private.apim.subscription_key"/>
</VerifyAPIKey>
`
		policies["AM-StripSubscriptionKey"] = fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<!-- Audit backend logs before cutover if a downstream service reads this header/query param. -->
<AssignMessage name="AM-StripSubscriptionKey">
  <DisplayName>AM-StripSubscriptionKey</DisplayName>
  <Remove>
    <Headers>
      <Header name="%s"/>
    </Headers>
    <QueryParams>
      <QueryParam name="%s"/>
    </QueryParams>
  </Remove>
</AssignMessage>
`, xmlEscapeAttr(hdr), xmlEscapeAttr(qry))
		preReqSteps = append(preReqSteps,
			stepXML("AM-ExtractSubscriptionKey", ""),
			stepXML("VAK-SubscriptionKey", ""),
			stepXML("AM-StripSubscriptionKey", ""),
		)
	}

	// Translate API-level policy elements.
	if api.Policy != nil && strings.TrimSpace(api.Policy.XML) != "" {
		root, err := parseElem(api.Policy.XML)
		if err != nil {
			return err
		}
		var headerSets, headerDeletes []kv
		var querySets, queryDeletes []kv
		stepIdx := 0

		for _, secName := range []string{"inbound", "backend", "outbound", "on-error"} {
			sec := childByName(root, secName)
			if sec == nil {
				continue
			}
			for _, ch := range sec.children {
				if ch.name == "base" {
					continue
				}
				stepIdx++
				switch ch.name {
				case "cors":
					hasCORS = true
					pXML, err := buildCORS(ch, opts.AllowInsecureCORSWaiver)
					if err != nil {
						return err
					}
					policies["CORS-Default"] = pXML
					preReqSteps = append([]string{stepXML("CORS-Default", "")}, preReqSteps...)

				case "validate-jwt", "validate-azure-ad-token":
					pName := fmt.Sprintf("VJ-ValidateToken-%d", stepIdx)
					policies[pName] = buildVerifyJWT(pName, ch)
					preReqSteps = append(preReqSteps, stepXML(pName, ""))

				case "set-header":
					hn := ch.attrs["name"]
					if hn == "" {
						continue
					}
					action := strings.ToLower(ch.attrs["exists-action"])
					if action == "delete" {
						headerDeletes = append(headerDeletes, kv{k: hn})
					} else {
						val := firstChildText(ch, "value")
						if strings.Contains(val, "@(") || strings.Contains(val, "@{") {
							todoComments = append(todoComments, fmt.Sprintf("TODO(apim2apigee): UNSUPPORTED policy=set-header name=%s reason=csharp-expression", hn))
							continue
						}
						headerSets = append(headerSets, kv{k: hn, v: escapeMessageTemplate(val)})
					}

				case "set-query-parameter":
					qn := ch.attrs["name"]
					if qn == "" {
						continue
					}
					action := strings.ToLower(ch.attrs["exists-action"])
					if action == "delete" {
						queryDeletes = append(queryDeletes, kv{k: qn})
					} else {
						val := firstChildText(ch, "value")
						if strings.Contains(val, "@(") || strings.Contains(val, "@{") {
							todoComments = append(todoComments, fmt.Sprintf("TODO(apim2apigee): UNSUPPORTED policy=set-query-parameter name=%s reason=csharp-expression", qn))
							continue
						}
						querySets = append(querySets, kv{k: qn, v: escapeMessageTemplate(val)})
					}

				case "rewrite-uri":
					tmpl := ch.attrs["template"]
					if tmpl == "" || strings.Contains(tmpl, "@(") || strings.Contains(tmpl, "@{") {
						todoComments = append(todoComments, "TODO(apim2apigee): UNSUPPORTED policy=rewrite-uri reason=dynamic-template")
						continue
					}
					hasRewrite = true
					pName := "AM-RewriteURI"
					copyQP := ""
					if strings.EqualFold(ch.attrs["copy-unmatched-params"], "false") {
						copyQP = "\n  <AssignVariable><Name>target.copy.queryparams</Name><Value>false</Value></AssignVariable>"
					}
					cleanTarget := strings.TrimRight(targetURL, "/") + "/" + strings.TrimLeft(tmpl, "/")
					policies[pName] = fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<AssignMessage name="%s">
  <DisplayName>%s</DisplayName>
  <AssignVariable>
    <Name>target.copy.pathsuffix</Name>
    <Value>false</Value>
  </AssignVariable>%s
  <AssignVariable>
    <Name>target.url</Name>
    <Value>%s</Value>
  </AssignVariable>
</AssignMessage>
`, pName, pName, copyQP, xmlEscapeText(cleanTarget))
					targetReqSteps = append(targetReqSteps, stepXML(pName, ""))

				case "rate-limit", "rate-limit-by-key", "quota", "quota-by-key":
					if ch.attrs["increment-condition"] != "" || ch.attrs["bandwidth"] != "" || ch.attrs["bandwidth-kb"] != "" {
						todoComments = append(todoComments, fmt.Sprintf("TODO(apim2apigee): UNSUPPORTED policy=%s reason=conditional-or-bandwidth", ch.name))
						continue
					}
					calls := ch.attrs["calls"]
					if calls == "" || calls == "0" {
						calls = "100"
					}
					period := ch.attrs["renewal-period"]
					if period == "" || period == "0" {
						period = "60"
					}
					identRef := "client_id"
					if api.SubscriptionRequired {
						identRef = "verifyapikey.VAK-SubscriptionKey.apim_subscription_id"
					}
					pName := fmt.Sprintf("Q-Limit-%d", stepIdx)
					policies[pName] = fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Quota name="%s">
  <DisplayName>%s</DisplayName>
  <Allow count="%s"/>
  <Interval>%s</Interval>
  <TimeUnit>second</TimeUnit>
  <Identifier ref="%s"/>
  <Distributed>true</Distributed>
  <Synchronous>false</Synchronous>
</Quota>
`, pName, pName, xmlEscapeAttr(calls), xmlEscapeAttr(period), xmlEscapeAttr(identRef))
					preReqSteps = append(preReqSteps, stepXML(pName, ""))
					if strings.HasPrefix(ch.name, "quota") {
						hasQuota403 = true
					}

				case "ip-filter":
					todoComments = append(todoComments, "TODO(apim2apigee): Move ip-filter to Google Cloud Armor (do not use AccessControl X_FORWARDED_FOR_LAST_IP behind Cloud LB).")

				case "xml-to-json":
					pName := fmt.Sprintf("X2J-%d", stepIdx)
					policies[pName] = fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<XMLToJSON name="%s">
  <DisplayName>%s</DisplayName>
  <Source>response</Source>
  <OutputVariable>response</OutputVariable>
</XMLToJSON>
`, pName, pName)
					postRespSteps = append(postRespSteps, stepXML(pName, ""))

				case "json-to-xml":
					pName := fmt.Sprintf("J2X-%d", stepIdx)
					policies[pName] = fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<JSONToXML name="%s">
  <DisplayName>%s</DisplayName>
  <Source>response</Source>
  <OutputVariable>response</OutputVariable>
</JSONToXML>
`, pName, pName)
					postRespSteps = append(postRespSteps, stepXML(pName, ""))

				case "mock-response":
					isMock = true
					policies["AM-MockResponse"] = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<AssignMessage name="AM-MockResponse">
  <DisplayName>AM-MockResponse</DisplayName>
  <Set>
    <StatusCode>200</StatusCode>
    <Headers>
      <Header name="Content-Type">application/json</Header>
    </Headers>
    <Payload contentType="application/json">{"mock": true}</Payload>
  </Set>
  <AssignTo createNew="true" transport="http" type="response"/>
</AssignMessage>
`
					cond := `not (request.verb = "OPTIONS" and request.header.origin != null and request.header.access-control-request-method != null)`
					postRespSteps = append(postRespSteps, stepXML("AM-MockResponse", cond))

				case "set-backend-service":
					if bu := ch.attrs["base-url"]; bu != "" && !strings.Contains(bu, "@(") {
						targetURL = bu
					} else if bid := ch.attrs["backend-id"]; bid != "" && backends[bid] != "" {
						targetURL = backends[bid]
					} else {
						todoComments = append(todoComments, "TODO(apim2apigee): UNSUPPORTED policy=set-backend-service reason=dynamic-or-unresolved-backend")
					}

				case "forward-request":
					if strings.EqualFold(ch.attrs["fail-on-error-status-code"], "true") {
						failOnError = true
					}
					if ts := ch.attrs["timeout"]; ts != "" {
						var secs int
						if _, err := fmt.Sscanf(ts, "%d", &secs); err == nil && secs > 0 {
							timeoutMs = secs * 1000
						}
					}

				default:
					tier := "B"
					if r, ok := assess.PolicyRegistry[ch.name]; ok {
						tier = r.Tier
					}
					todoComments = append(todoComments, fmt.Sprintf("TODO(apim2apigee): UNSUPPORTED policy=%s section=%s tier=%s", ch.name, secName, tier))
				}
			}
		}

		if len(headerSets) > 0 || len(querySets) > 0 || len(headerDeletes) > 0 || len(queryDeletes) > 0 {
			policies["AM-HeadersAndParams"] = buildHeadersAndParams("AM-HeadersAndParams", headerSets, querySets, headerDeletes, queryDeletes)
			preReqSteps = append(preReqSteps, stepXML("AM-HeadersAndParams", ""))
		}
	}
	_ = hasRewrite
	_ = hasCORS

	if hasQuota403 {
		policies["AM-Quota403"] = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<AssignMessage name="AM-Quota403">
  <DisplayName>AM-Quota403</DisplayName>
  <Set>
    <StatusCode>403</StatusCode>
    <ReasonPhrase>Forbidden</ReasonPhrase>
    <Headers><Header name="Content-Type">application/json</Header></Headers>
    <Payload contentType="application/json">{"statusCode": 403, "message": "Out of call volume quota."}</Payload>
  </Set>
  <AssignTo createNew="false" transport="http" type="response"/>
</AssignMessage>
`
		proxyFaultRules = append(proxyFaultRules, `    <FaultRule name="QuotaExceeded">
      <Condition>fault.name = "QuotaViolation"</Condition>
      <Step><Name>AM-Quota403</Name></Step>
    </FaultRule>`)
	}

	// Write policy XML files.
	policyNames := make([]string, 0, len(policies))
	for k := range policies {
		policyNames = append(policyNames, k)
	}
	sort.Strings(policyNames)
	for _, k := range policyNames {
		if err := os.WriteFile(filepath.Join(baseDir, "policies", k+".xml"), []byte(policies[k]), 0o644); err != nil {
			return err
		}
	}

	// Copy OpenAPI spec as proxy resource if present.
	var resourcesXML string
	if api.Spec != nil && opts.InventoryDir != "" && api.Spec.Format == "openapi" {
		src := filepath.Join(opts.InventoryDir, filepath.FromSlash(api.Spec.Relative))
		if data, err := os.ReadFile(src); err == nil {
			oasDir := filepath.Join(baseDir, "resources", "oas")
			_ = os.MkdirAll(oasDir, 0o755)
			ext := ".json"
			if api.Spec.IsYAML {
				ext = ".yaml"
			}
			_ = os.WriteFile(filepath.Join(oasDir, "openapi"+ext), data, 0o644)
			resourcesXML = fmt.Sprintf("  <Resources>\n    <Resource>oas://openapi%s</Resource>\n  </Resources>\n", ext)
		}
	}

	basePath := "/" + strings.TrimLeft(strings.TrimSpace(api.Path), "/")
	routeXML := "  <RouteRule name=\"default\">\n    <TargetEndpoint>default</TargetEndpoint>\n  </RouteRule>"
	targetListXML := "  <TargetEndpoints>\n    <TargetEndpoint>default</TargetEndpoint>\n  </TargetEndpoints>\n"
	if isMock {
		routeXML = "  <RouteRule name=\"noroute\"/>"
		targetListXML = ""
	}

	var todoBlock strings.Builder
	for _, c := range todoComments {
		fmt.Fprintf(&todoBlock, "<!-- %s -->\n", strings.ReplaceAll(c, "--", "- -"))
	}

	faultBlock := ""
	if len(proxyFaultRules) > 0 {
		faultBlock = "  <!-- ProxyEndpoint FaultRules evaluate bottom-up. -->\n  <FaultRules>\n" + strings.Join(proxyFaultRules, "\n") + "\n  </FaultRules>\n"
	}

	proxyEndpoint := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
%s<ProxyEndpoint name="default">
%s  <DefaultFaultRule name="default-fault">
    <AlwaysEnforce>true</AlwaysEnforce>
    <Step><Name>AM-DefaultFault</Name></Step>
  </DefaultFaultRule>
  <PreFlow name="PreFlow">
    <Request>
%s    </Request>
    <Response/>
  </PreFlow>
  <Flows/>
  <PostFlow name="PostFlow">
    <Request/>
    <Response>
%s    </Response>
  </PostFlow>
  <HTTPProxyConnection>
    <BasePath>%s</BasePath>
  </HTTPProxyConnection>
%s
</ProxyEndpoint>
`, todoBlock.String(), faultBlock, strings.Join(preReqSteps, ""), strings.Join(postRespSteps, ""), xmlEscapeText(basePath), routeXML)

	if err := os.WriteFile(filepath.Join(baseDir, "proxies", "default.xml"), []byte(proxyEndpoint), 0o644); err != nil {
		return err
	}

	if !isMock {
		successCodes := "1xx,2xx,3xx,4xx,5xx"
		if failOnError {
			successCodes = "1xx,2xx,3xx"
		}
		sslXML := ""
		if strings.HasPrefix(strings.ToLower(targetURL), "https://") {
			sslXML = `    <SSLInfo>
      <Enabled>true</Enabled>
      <Enforce>true</Enforce>
      <IgnoreValidationErrors>false</IgnoreValidationErrors>
      <TrustStore>ref://default-truststore</TrustStore>
    </SSLInfo>
`
		}
		targetEndpoint := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<!-- TargetEndpoint FaultRules evaluate top-down. Align Cloud LB timeoutSec above io.timeout.millis. -->
<TargetEndpoint name="default">
  <DefaultFaultRule name="default-fault">
    <AlwaysEnforce>true</AlwaysEnforce>
    <Step><Name>AM-DefaultFault</Name></Step>
  </DefaultFaultRule>
  <PreFlow name="PreFlow">
    <Request>
%s    </Request>
    <Response/>
  </PreFlow>
  <Flows/>
  <PostFlow name="PostFlow">
    <Request/>
    <Response/>
  </PostFlow>
  <HTTPTargetConnection>
    <Properties>
      <Property name="success.codes">%s</Property>
      <Property name="io.timeout.millis">%d</Property>
      <Property name="connect.timeout.millis">10000</Property>
      <Property name="keepalive.timeout.millis">60000</Property>
    </Properties>
%s    <URL>%s</URL>
  </HTTPTargetConnection>
</TargetEndpoint>
`, strings.Join(targetReqSteps, ""), successCodes, timeoutMs, sslXML, xmlEscapeText(targetURL))
		if err := os.WriteFile(filepath.Join(baseDir, "targets", "default.xml"), []byte(targetEndpoint), 0o644); err != nil {
			return err
		}
	}

	var polRefs strings.Builder
	for _, k := range policyNames {
		fmt.Fprintf(&polRefs, "    <Policy>%s</Policy>\n", k)
	}
	manifest := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<!-- apim2apigee:source-sha256=%s -->
<!-- Generated from Azure APIM API %s; edit via PR and keep source-sha256 to track drift. -->
<APIProxy name="%s">
  <DisplayName>%s</DisplayName>
  <Description>Migrated from Azure APIM (%s)</Description>
  <Policies>
%s  </Policies>
  <ProxyEndpoints>
    <ProxyEndpoint>default</ProxyEndpoint>
  </ProxyEndpoints>
%s%s</APIProxy>
`, api.SourceSHA256, xmlEscapeText(api.ID), xmlEscapeAttr(proxyName), xmlEscapeText(api.DisplayName), xmlEscapeText(api.ID), polRefs.String(), resourcesXML, targetListXML)

	return os.WriteFile(filepath.Join(baseDir, proxyName+".xml"), []byte(manifest), 0o644)
}

func scaffoldSharedFlowStub(sfRoot, sfName string, pf model.PolicyDoc) error {
	dir := filepath.Join(sfRoot, sfName, "sharedflowbundle")
	if err := os.MkdirAll(filepath.Join(dir, "sharedflows"), 0o755); err != nil {
		return err
	}
	sfXML := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<!-- TODO(apim2apigee): Translate Azure APIM policy fragment %s (source-sha256=%s) -->
<SharedFlow name="default"/>
`, xmlEscapeText(pf.ID), pf.SHA256)
	if err := os.WriteFile(filepath.Join(dir, "sharedflows", "default.xml"), []byte(sfXML), 0o644); err != nil {
		return err
	}
	manifest := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<!-- apim2apigee:source-sha256=%s -->
<SharedFlowBundle name="%s">
  <DisplayName>%s</DisplayName>
  <SharedFlows>
    <SharedFlow>default</SharedFlow>
  </SharedFlows>
</SharedFlowBundle>
`, pf.SHA256, xmlEscapeAttr(sfName), xmlEscapeText(sfName))
	return os.WriteFile(filepath.Join(dir, sfName+".xml"), []byte(manifest), 0o644)
}

type kv struct{ k, v string }

func buildCORS(ch *elem, allowWaiver bool) (string, error) {
	allowCreds := strings.EqualFold(ch.attrs["allow-credentials"], "true")
	var origins []string
	if ao := childByName(ch, "allowed-origins"); ao != nil {
		for _, o := range ao.children {
			if o.name == "origin" && strings.TrimSpace(o.text) != "" {
				origins = append(origins, strings.TrimSpace(o.text))
			}
		}
	}
	if len(origins) == 0 {
		origins = []string{"https://replace-me.example.com"}
	}
	for _, o := range origins {
		if o == "*" && allowCreds && !allowWaiver {
			return "", errors.New("CORS allows origin '*' with allow-credentials='true' (Apigee reflects arbitrary origins verbatim); restrict origins or pass --allow-insecure-cors-waiver with a signed waiver")
		}
	}
	methods := collectChildTexts(childByName(ch, "allowed-methods"), "method")
	if len(methods) == 0 {
		methods = []string{"GET", "POST", "PUT", "DELETE", "OPTIONS"}
	}
	headers := collectChildTexts(childByName(ch, "allowed-headers"), "header")
	if len(headers) == 0 {
		headers = []string{"Authorization", "Content-Type"}
	}
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<CORS name="CORS-Default">
  <DisplayName>CORS-Default</DisplayName>
  <AllowOrigins>%s</AllowOrigins>
  <AllowMethods>%s</AllowMethods>
  <AllowHeaders>%s</AllowHeaders>
  <AllowCredentials>%t</AllowCredentials>
  <GeneratePreflightResponse>true</GeneratePreflightResponse>
  <MaxAge>3600</MaxAge>
</CORS>
`, xmlEscapeText(strings.Join(origins, ", ")), xmlEscapeText(strings.Join(methods, ", ")), xmlEscapeText(strings.Join(headers, ", ")), allowCreds), nil
}

func buildVerifyJWT(name string, ch *elem) string {
	jwksURI := "https://login.microsoftonline.com/common/discovery/v2.0/keys"
	if oc := childByName(ch, "openid-config"); oc != nil && oc.attrs["url"] != "" {
		jwksURI = oc.attrs["url"]
	}
	iss := firstGrandchildText(ch, "issuers", "issuer")
	aud := firstGrandchildText(ch, "audiences", "audience")
	var extra strings.Builder
	if iss != "" {
		fmt.Fprintf(&extra, "  <Issuer>%s</Issuer>\n", xmlEscapeText(iss))
	}
	if aud != "" {
		fmt.Fprintf(&extra, "  <Audience>%s</Audience>\n", xmlEscapeText(aud))
	}
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<VerifyJWT name="%s" continueOnError="false">
  <DisplayName>%s</DisplayName>
  <Algorithm>RS256</Algorithm>
  <PublicKey>
    <JWKS uri="%s"/>
  </PublicKey>
%s</VerifyJWT>
`, name, name, xmlEscapeAttr(jwksURI), extra.String())
}

func buildHeadersAndParams(name string, hSets, qSets, hDels, qDels []kv) string {
	var b strings.Builder
	fmt.Fprintf(&b, "<?xml version=\"1.0\" encoding=\"UTF-8\" standalone=\"yes\"?>\n<AssignMessage name=\"%s\">\n  <DisplayName>%s</DisplayName>\n", name, name)
	if len(hSets) > 0 || len(qSets) > 0 {
		b.WriteString("  <Set>\n")
		if len(hSets) > 0 {
			b.WriteString("    <Headers>\n")
			for _, p := range hSets {
				fmt.Fprintf(&b, "      <Header name=\"%s\">%s</Header>\n", xmlEscapeAttr(p.k), xmlEscapeText(p.v))
			}
			b.WriteString("    </Headers>\n")
		}
		if len(qSets) > 0 {
			b.WriteString("    <QueryParams>\n")
			for _, p := range qSets {
				fmt.Fprintf(&b, "      <QueryParam name=\"%s\">%s</QueryParam>\n", xmlEscapeAttr(p.k), xmlEscapeText(p.v))
			}
			b.WriteString("    </QueryParams>\n")
		}
		b.WriteString("  </Set>\n")
	}
	if len(hDels) > 0 || len(qDels) > 0 {
		b.WriteString("  <Remove>\n")
		if len(hDels) > 0 {
			b.WriteString("    <Headers>\n")
			for _, p := range hDels {
				fmt.Fprintf(&b, "      <Header name=\"%s\"/>\n", xmlEscapeAttr(p.k))
			}
			b.WriteString("    </Headers>\n")
		}
		if len(qDels) > 0 {
			b.WriteString("    <QueryParams>\n")
			for _, p := range qDels {
				fmt.Fprintf(&b, "      <QueryParam name=\"%s\"/>\n", xmlEscapeAttr(p.k))
			}
			b.WriteString("    </QueryParams>\n")
		}
		b.WriteString("  </Remove>\n")
	}
	b.WriteString("</AssignMessage>\n")
	return b.String()
}

// ZipAPIProxy packages the apiproxy/ directory inside proxyDir into a ZIP byte slice.
func ZipAPIProxy(proxyDir string) ([]byte, error) {
	apiproxyDir := filepath.Join(proxyDir, "apiproxy")
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	err := filepath.Walk(apiproxyDir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(proxyDir, path)
		if err != nil {
			return err
		}
		fw, err := zw.Create(filepath.ToSlash(rel))
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		_, err = fw.Write(data)
		return err
	})
	if err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// escapeMessageTemplate neutralizes literal braces so static APIM strings are
// not evaluated as Apigee MessageTemplate expressions (while leaving {{...}}
// redacted/named-value placeholders intact for explicit migration).
func escapeMessageTemplate(s string) string {
	t := strings.TrimSpace(s)
	if strings.HasPrefix(t, "{{") && strings.HasSuffix(t, "}}") {
		return t
	}
	t = strings.ReplaceAll(t, "{", `\{`)
	t = strings.ReplaceAll(t, "}", `\}`)
	return t
}

func stepXML(name, cond string) string {
	if cond == "" {
		return fmt.Sprintf("      <Step><Name>%s</Name></Step>\n", name)
	}
	return fmt.Sprintf("      <Step>\n        <Condition>%s</Condition>\n        <Name>%s</Name>\n      </Step>\n", xmlEscapeText(cond), name)
}

func sanitizePolicyName(s string) string {
	out := strings.Trim(nameSanRe.ReplaceAllString(s, "-"), "-")
	if out == "" {
		return "policy"
	}
	return out
}

func xmlEscapeText(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

func xmlEscapeAttr(s string) string {
	return strings.ReplaceAll(xmlEscapeText(s), `"`, "&quot;")
}

func parseElem(raw string) (*elem, error) {
	dec := xml.NewDecoder(strings.NewReader(raw))
	var stack []*elem
	var root *elem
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
			n := &elem{name: strings.ToLower(t.Name.Local), attrs: attrs}
			if len(stack) == 0 {
				root = n
			} else {
				stack[len(stack)-1].children = append(stack[len(stack)-1].children, n)
			}
			stack = append(stack, n)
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

func childByName(e *elem, name string) *elem {
	if e == nil {
		return nil
	}
	for _, ch := range e.children {
		if ch.name == name {
			return ch
		}
	}
	return nil
}

func firstChildText(e *elem, name string) string {
	if ch := childByName(e, name); ch != nil {
		return strings.TrimSpace(ch.text)
	}
	return ""
}

func firstGrandchildText(e *elem, child, grand string) string {
	return firstChildText(childByName(e, child), grand)
}

func collectChildTexts(e *elem, name string) []string {
	if e == nil {
		return nil
	}
	var out []string
	for _, ch := range e.children {
		if ch.name == name && strings.TrimSpace(ch.text) != "" {
			out = append(out, strings.TrimSpace(ch.text))
		}
	}
	return out
}
