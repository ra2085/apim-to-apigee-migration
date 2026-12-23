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

// Package validate runs offline Apigee XML/AST checks and optional server-side
// validation via POST /v1/organizations/{org}/apis?name={name}&action=validate.
package validate

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/ra2085/apim-to-apigee-migration/internal/model"
	"github.com/ra2085/apim-to-apigee-migration/internal/rest"
	"github.com/ra2085/apim-to-apigee-migration/internal/scaffold"
)

// Options configures validation.
type Options struct {
	Dir            string
	Offline        bool
	Strict         bool
	Org            string
	ApigeeEndpoint string
}

var (
	authOrValidationPolicies = map[string]bool{
		"VerifyJWT":                   true,
		"VerifyJWS":                   true,
		"OAuthV2":                     true,
		"VerifyAPIKey":                true,
		"HMAC":                        true,
		"OASValidation":               true,
		"JSONThreatProtection":        true,
		"XMLThreatProtection":         true,
		"RegularExpressionProtection": true,
		"MessageValidation":           true,
	}
	templateCommaSpaceRe = regexp.MustCompile(`(?i)\b(firstnonnull|jsonPath)\([^)]*,\s+`)
	doubleBraceRe        = regexp.MustCompile(`\{\{[^{}]+\}\}`)
	noValueRe            = regexp.MustCompile(`<no value>`)
	secretRe             = regexp.MustCompile(`(-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----|AIza[0-9A-Za-z_-]{35}|AKIA[0-9A-Z]{16}|gh[pousr]_[A-Za-z0-9]{20,}|sk-[A-Za-z0-9_-]{20,}|(?i)AccountKey=[A-Za-z0-9+/=]{16,}|(?i)SharedAccessKey=[A-Za-z0-9+/=]{16,}|(?i)[?&]sig=[A-Za-z0-9%+/=_-]{16,})`)
	jsBadRe              = regexp.MustCompile(`\.(asJSON|asXML)\b|\bwaitForComplete\s*\(`)
	xmlCommentRe         = regexp.MustCompile(`(?s)<!--.*?-->`)
)

// Run discovers proxy directories (containing apiproxy/) under opts.Dir and validates them.
func Run(ctx context.Context, client *rest.Client, opts Options) (*model.ValidationReport, error) {
	proxyDirs, err := findProxyDirs(opts.Dir)
	if err != nil {
		return nil, err
	}
	rep := &model.ValidationReport{}
	if len(proxyDirs) == 0 {
		return rep, fmt.Errorf("no apiproxy/ directories found under %q", opts.Dir)
	}

	var base string
	if !opts.Offline && opts.Org != "" {
		base, err = rest.NormalizeBaseURL(opts.ApigeeEndpoint)
		if err != nil {
			return nil, err
		}
		rep.ServerChecked = true
	}

	for _, pd := range proxyDirs {
		proxyName := filepath.Base(pd)
		rep.ProxiesChecked++
		findings := checkProxyOffline(pd, proxyName, opts.Strict)
		rep.Findings = append(rep.Findings, findings...)

		if rep.ServerChecked && client != nil {
			zipData, err := scaffold.ZipAPIProxy(pd)
			if err != nil {
				rep.Findings = append(rep.Findings, model.ValidationFinding{
					RuleID: "SRV-ZIP", Severity: "ERROR", Proxy: proxyName, Message: err.Error(),
				})
				continue
			}
			u := fmt.Sprintf("%s/v1/organizations/%s/apis?name=%s&action=validate",
				base, url.PathEscape(opts.Org), url.QueryEscape(proxyName))
			if err := client.DoMultipartFile(ctx, "POST", u, "file", proxyName+".zip", zipData, nil); err != nil {
				rep.Findings = append(rep.Findings, model.ValidationFinding{
					RuleID: "SRV-VALIDATE", Severity: "ERROR", Proxy: proxyName, Message: err.Error(),
				})
			}
		}
	}

	for _, f := range rep.Findings {
		if f.Severity == "ERROR" {
			rep.Errors++
		} else {
			rep.Warnings++
		}
	}
	return rep, nil
}

func findProxyDirs(root string) ([]string, error) {
	if fi, err := os.Stat(filepath.Join(root, "apiproxy")); err == nil && fi.IsDir() {
		return []string{root}, nil
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	var dirs []string
	for _, e := range entries {
		if !e.IsDir() || e.Name() == "sharedflows" {
			continue
		}
		p := filepath.Join(root, e.Name())
		if fi, err := os.Stat(filepath.Join(p, "apiproxy")); err == nil && fi.IsDir() {
			dirs = append(dirs, p)
		}
	}
	return dirs, nil
}

func checkProxyOffline(proxyDir, proxyName string, strict bool) []model.ValidationFinding {
	var out []model.ValidationFinding
	apiproxy := filepath.Join(proxyDir, "apiproxy")

	definedPolicies := map[string]bool{}
	definedPolicyType := map[string]string{}
	referencedPolicies := map[string]bool{}
	definedTargets := map[string]bool{}

	polDir := filepath.Join(apiproxy, "policies")
	if entries, err := os.ReadDir(polDir); err == nil {
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".xml") {
				continue
			}
			rel := filepath.ToSlash(filepath.Join("apiproxy", "policies", e.Name()))
			data, err := os.ReadFile(filepath.Join(polDir, e.Name()))
			if err != nil {
				continue
			}
			content := string(data)
			if err := checkWellFormed(content); err != nil {
				out = append(out, finding("XML-001", "ERROR", proxyName, rel, err.Error()))
				continue
			}
			doc, err := parseDoc(content)
			if err != nil || doc == nil {
				continue
			}
			pName := doc.attrs["name"]
			if pName == "" {
				pName = strings.TrimSuffix(e.Name(), ".xml")
			}
			definedPolicies[pName] = true
			definedPolicyType[pName] = doc.name

			out = append(out, checkCommonContent(proxyName, rel, content, strict)...)
			out = append(out, checkPolicyDoc(proxyName, rel, doc)...)
		}
	}

	tgtDir := filepath.Join(apiproxy, "targets")
	if entries, err := os.ReadDir(tgtDir); err == nil {
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".xml") {
				continue
			}
			rel := filepath.ToSlash(filepath.Join("apiproxy", "targets", e.Name()))
			data, err := os.ReadFile(filepath.Join(tgtDir, e.Name()))
			if err != nil {
				continue
			}
			content := string(data)
			if err := checkWellFormed(content); err != nil {
				out = append(out, finding("XML-001", "ERROR", proxyName, rel, err.Error()))
				continue
			}
			doc, _ := parseDoc(content)
			if doc != nil {
				tName := doc.attrs["name"]
				if tName == "" {
					tName = strings.TrimSuffix(e.Name(), ".xml")
				}
				definedTargets[tName] = true
				out = append(out, checkCommonContent(proxyName, rel, content, strict)...)
				out = append(out, checkEndpointDoc(proxyName, rel, doc, false, referencedPolicies, definedPolicyType, nil)...)
			}
		}
	}

	pxDir := filepath.Join(apiproxy, "proxies")
	proxyEndpointCount := 0
	if entries, err := os.ReadDir(pxDir); err == nil {
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".xml") {
				continue
			}
			proxyEndpointCount++
			rel := filepath.ToSlash(filepath.Join("apiproxy", "proxies", e.Name()))
			data, err := os.ReadFile(filepath.Join(pxDir, e.Name()))
			if err != nil {
				continue
			}
			content := string(data)
			if err := checkWellFormed(content); err != nil {
				out = append(out, finding("XML-001", "ERROR", proxyName, rel, err.Error()))
				continue
			}
			doc, _ := parseDoc(content)
			if doc != nil {
				out = append(out, checkCommonContent(proxyName, rel, content, strict)...)
				out = append(out, checkEndpointDoc(proxyName, rel, doc, true, referencedPolicies, definedPolicyType, definedTargets)...)
			}
		}
	}
	if proxyEndpointCount > 10 {
		out = append(out, finding("LIM-001", "ERROR", proxyName, "apiproxy/proxies", fmt.Sprintf("%d ProxyEndpoints exceed Apigee limit of 10", proxyEndpointCount)))
	}

	// Cross-reference policy steps.
	for ref := range referencedPolicies {
		if !definedPolicies[ref] {
			out = append(out, finding("BN-010", "ERROR", proxyName, "", fmt.Sprintf("Dangling step reference to missing policy %q", ref)))
		}
	}
	for def := range definedPolicies {
		if !referencedPolicies[def] {
			out = append(out, finding("BN-005", "WARN", proxyName, "", fmt.Sprintf("Policy %q is never attached to any flow", def)))
		}
	}

	// Check JS resources.
	jscDir := filepath.Join(apiproxy, "resources", "jsc")
	if entries, err := os.ReadDir(jscDir); err == nil {
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".js") {
				continue
			}
			data, err := os.ReadFile(filepath.Join(jscDir, e.Name()))
			if err == nil && jsBadRe.Match(data) {
				out = append(out, finding("PERF-001", "ERROR", proxyName, "apiproxy/resources/jsc/"+e.Name(), "Avoid .asJSON, .asXML, or waitForComplete() in Rhino JS policies."))
			}
		}
	}

	return out
}

func checkCommonContent(proxyName, rel, content string, strict bool) []model.ValidationFinding {
	var out []model.ValidationFinding
	noComments := xmlCommentRe.ReplaceAllString(content, "")
	if secretRe.MatchString(content) {
		out = append(out, finding("SEC-004", "ERROR", proxyName, rel, "Potential hardcoded secret detected."))
	}
	if noValueRe.MatchString(noComments) || strings.Contains(noComments, "<base") || strings.Contains(noComments, "<include-fragment") || doubleBraceRe.MatchString(noComments) {
		sev := "WARN"
		if strict {
			sev = "ERROR"
		}
		out = append(out, finding("MIG-001", sev, proxyName, rel, "Unresolved migration artifact ({{...}}, <base/>, <include-fragment/>, or <no value>)."))
	}
	if strings.Contains(content, "TODO(apim2apigee)") {
		sev := "WARN"
		if strict {
			sev = "ERROR"
		}
		out = append(out, finding("MIG-001", sev, proxyName, rel, "Contains pending TODO(apim2apigee) marker."))
	}
	if templateCommaSpaceRe.MatchString(noComments) {
		out = append(out, finding("SEC-006", "ERROR", proxyName, rel, "Space after comma inside firstnonnull() or jsonPath() breaks Apigee MessageTemplate resolution."))
	}
	return out
}

func checkPolicyDoc(proxyName, rel string, doc *xnode) []model.ValidationFinding {
	var out []model.ValidationFinding
	if authOrValidationPolicies[doc.name] && strings.EqualFold(doc.attrs["continueOnError"], "true") {
		out = append(out, finding("SEC-003", "ERROR", proxyName, rel, fmt.Sprintf("Auth/validation policy %s must not set continueOnError='true'.", doc.name)))
	}
	switch doc.name {
	case "CORS":
		orig := strings.TrimSpace(childText(doc, "AllowOrigins"))
		creds := strings.EqualFold(strings.TrimSpace(childText(doc, "AllowCredentials")), "true")
		if orig == "*" && creds {
			out = append(out, finding("SEC-005", "ERROR", proxyName, rel, "CORS AllowOrigins='*' with AllowCredentials='true' reflects arbitrary origins verbatim."))
		}
	case "AssignMessage":
		if rem := findNode(doc, "Remove"); rem != nil {
			for _, kind := range []string{"Headers", "QueryParams", "FormParams"} {
				if g := findNode(rem, kind); g != nil && len(g.children) == 0 {
					out = append(out, finding("SEC-011", "ERROR", proxyName, rel, fmt.Sprintf("Empty <Remove><%s/></Remove> deletes every item.", kind)))
				}
			}
		}
	case "VerifyJWT":
		if strings.TrimSpace(childText(doc, "Algorithm")) == "" {
			out = append(out, finding("SEC-012", "ERROR", proxyName, rel, "VerifyJWT must hardcode <Algorithm>."))
		}
		if jwks := findDeep(doc, "JWKS"); jwks != nil && jwks.attrs["uriRef"] != "" {
			out = append(out, finding("SEC-012", "ERROR", proxyName, rel, "VerifyJWT must use a static <JWKS uri=...>, not dynamic uriRef."))
		}
		for _, cl := range findAllDeep(doc, "Claim") {
			if cl.attrs["ref"] != "" && !strings.EqualFold(cl.attrs["wantFaultIfUnresolved"], "true") {
				out = append(out, finding("SEC-012", "ERROR", proxyName, rel, "VerifyJWT <Claim ref=...> must set wantFaultIfUnresolved='true'."))
			}
		}
	case "AccessControl":
		vb := strings.TrimSpace(childText(doc, "ValidateBasedOn"))
		if vb == "X_FORWARDED_FOR_LAST_IP" || vb == "X_FORWARDED_FOR_FIRST_IP" || vb == "X_FORWARDED_FOR_ALL_IP" {
			out = append(out, finding("SEC-013", "ERROR", proxyName, rel, "AccessControl "+vb+" is unsafe/inaccurate behind Cloud LB; enforce IP allowlists in Cloud Armor."))
		}
		if !strings.EqualFold(strings.TrimSpace(childText(doc, "IgnoreTrueClientIPHeader")), "true") {
			out = append(out, finding("SEC-013", "WARN", proxyName, rel, "AccessControl should set IgnoreTrueClientIPHeader=true unless a trusted CDN overwrites it."))
		}
	case "Javascript":
		if tl := doc.attrs["timeLimit"]; tl != "" {
			if ms, err := strconv.Atoi(tl); err == nil && ms > 500 {
				out = append(out, finding("PERF-001", "ERROR", proxyName, rel, fmt.Sprintf("Javascript timeLimit=%d exceeds 500 ms.", ms)))
			}
		}
	case "KeyValueMapOperations":
		exp := strings.TrimSpace(childText(doc, "ExpiryTimeInSecs"))
		if exp == "" {
			out = append(out, finding("PERF-002", "WARN", proxyName, rel, "KeyValueMapOperations should set ExpiryTimeInSecs >= 300."))
		} else if secs, err := strconv.Atoi(exp); err == nil && secs <= 0 {
			out = append(out, finding("PERF-002", "ERROR", proxyName, rel, "KeyValueMapOperations ExpiryTimeInSecs <= 0 disables L1 cache."))
		}
	}
	return out
}

func checkEndpointDoc(proxyName, rel string, doc *xnode, isProxy bool, referenced map[string]bool, polTypes map[string]string, definedTargets map[string]bool) []model.ValidationFinding {
	var out []model.ValidationFinding
	for _, st := range findAllDeep(doc, "Step") {
		if nm := strings.TrimSpace(childText(st, "Name")); nm != "" {
			referenced[nm] = true
		}
	}
	// No RaiseFault inside FaultRules / DefaultFaultRule.
	for _, container := range append(findAllDeep(doc, "FaultRule"), findAllDeep(doc, "DefaultFaultRule")...) {
		for _, st := range findAllDeep(container, "Step") {
			nm := strings.TrimSpace(childText(st, "Name"))
			if polTypes[nm] == "RaiseFault" {
				out = append(out, finding("SEC-007", "ERROR", proxyName, rel, fmt.Sprintf("Do not invoke RaiseFault (%s) inside FaultRules/DefaultFaultRule; use AssignMessage.", nm)))
			}
		}
	}
	dfr := findNode(doc, "DefaultFaultRule")
	if dfr == nil || !strings.EqualFold(strings.TrimSpace(childText(dfr, "AlwaysEnforce")), "true") {
		out = append(out, finding("FR-001", "WARN", proxyName, rel, "Attach DefaultFaultRule with AlwaysEnforce=true to sanitize errors."))
	}
	if flows := findNode(doc, "Flows"); flows != nil {
		if len(findAllDirect(flows, "Flow")) > 200 {
			out = append(out, finding("LIM-001", "ERROR", proxyName, rel, "Flows exceed Apigee limit of 200 per proxy."))
		}
	}
	if ef := findDeep(doc, "EventFlow"); ef != nil {
		steps := findAllDeep(ef, "Step")
		if len(steps) > 5 {
			out = append(out, finding("LIM-001", "ERROR", proxyName, rel, "EventFlow exceeds Apigee limit of 5 policies."))
		}
		for _, st := range steps {
			nm := strings.TrimSpace(childText(st, "Name"))
			if polTypes[nm] == "AssignMessage" {
				out = append(out, finding("LIM-001", "ERROR", proxyName, rel, "AssignMessage is not allowed inside EventFlow."))
			}
		}
	}
	if isProxy {
		for _, rr := range findAllDirect(doc, "RouteRule") {
			if te := strings.TrimSpace(childText(rr, "TargetEndpoint")); te != "" && !definedTargets[te] {
				out = append(out, finding("PD-001", "ERROR", proxyName, rel, fmt.Sprintf("RouteRule references undefined TargetEndpoint %q.", te)))
			}
		}
	} else {
		if htc := findNode(doc, "HTTPTargetConnection"); htc != nil {
			u := strings.TrimSpace(childText(htc, "URL"))
			ssl := findNode(htc, "SSLInfo")
			if ssl != nil && strings.EqualFold(strings.TrimSpace(childText(ssl, "IgnoreValidationErrors")), "true") {
				out = append(out, finding("SEC-008", "ERROR", proxyName, rel, "SSLInfo IgnoreValidationErrors must not be true."))
			}
			if strings.HasPrefix(strings.ToLower(u), "https://") && (ssl == nil || !strings.EqualFold(strings.TrimSpace(childText(ssl, "Enforce")), "true")) {
				out = append(out, finding("SEC-008", "WARN", proxyName, rel, "HTTPS target should configure SSLInfo with Enforce=true and an explicit TrustStore."))
			}
		}
	}
	return out
}

func checkWellFormed(s string) error {
	dec := xml.NewDecoder(strings.NewReader(s))
	dec.Strict = true
	for {
		if _, err := dec.Token(); err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
	}
}

type xnode struct {
	name     string
	attrs    map[string]string
	text     string
	children []*xnode
}

func parseDoc(raw string) (*xnode, error) {
	dec := xml.NewDecoder(strings.NewReader(raw))
	var stack []*xnode
	var root *xnode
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
				attrs[a.Name.Local] = a.Value
			}
			n := &xnode{name: t.Name.Local, attrs: attrs}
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

func findNode(n *xnode, name string) *xnode {
	for _, ch := range n.children {
		if ch.name == name {
			return ch
		}
	}
	return nil
}

func findAllDirect(n *xnode, name string) []*xnode {
	var out []*xnode
	for _, ch := range n.children {
		if ch.name == name {
			out = append(out, ch)
		}
	}
	return out
}

func findDeep(n *xnode, name string) *xnode {
	if n.name == name {
		return n
	}
	for _, ch := range n.children {
		if r := findDeep(ch, name); r != nil {
			return r
		}
	}
	return nil
}

func findAllDeep(n *xnode, name string) []*xnode {
	var out []*xnode
	var walk func(*xnode)
	walk = func(cur *xnode) {
		if cur.name == name {
			out = append(out, cur)
		}
		for _, ch := range cur.children {
			walk(ch)
		}
	}
	walk(n)
	return out
}

func childText(n *xnode, name string) string {
	if ch := findNode(n, name); ch != nil {
		return ch.text
	}
	return ""
}

func finding(rule, sev, proxy, file, msg string) model.ValidationFinding {
	return model.ValidationFinding{RuleID: rule, Severity: sev, Proxy: proxy, File: file, Message: msg}
}
