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
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"

	"github.com/ra2085/apim-to-apigee-migration/internal/model"
)

var (
	sensitiveNameTokens = []string{
		"authorization",
		"key",
		"secret",
		"token",
		"password",
		"passwd",
		"sas",
		"sig",
		"cookie",
		"credential",
		"apikey",
		"api-key",
		"api_key",
		"ocp-apim-subscription-key",
		"subscription-key",
		"code",
	}

	namedValueRefRe = regexp.MustCompile(`^\{\{[^{}]+\}\}$`)
	redactedRefRe   = regexp.MustCompile(`^\{\{REDACTED_LITERAL:[a-f0-9]{12}\}\}$`)
	apigeeKeyRe     = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

	residualSecretPatterns = []struct {
		name string
		re   *regexp.Regexp
	}{
		{"private-key", regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----[\s\S]*?-----END [A-Z0-9 ]*PRIVATE KEY-----`)},
		{"google-api-key", regexp.MustCompile(`AIza[0-9A-Za-z_-]{35}`)},
		{"aws-access-key", regexp.MustCompile(`AKIA[0-9A-Z]{16}`)},
		{"github-token", regexp.MustCompile(`gh[pousr]_[A-Za-z0-9]{20,}`)},
		{"openai-style-key", regexp.MustCompile(`sk-[A-Za-z0-9_-]{20,}`)},
		{"azure-account-key", regexp.MustCompile(`(?i)AccountKey=[A-Za-z0-9+/=]{16,}`)},
		{"azure-shared-access-key", regexp.MustCompile(`(?i)SharedAccessKey=[A-Za-z0-9+/=]{16,}`)},
		{"sas-signature", regexp.MustCompile(`(?i)([?&])sig=[A-Za-z0-9%+/=_-]{16,}`)},
		{"bearer-literal", regexp.MustCompile(`(?i)Bearer\s+[A-Za-z0-9._~+/=-]{16,}`)},
	}
)

// RedactInventory runs structural AST redaction followed by a stdlib regex guard
// across policies, named values, backends, and subscriptions, producing a
// metadata-only SecretsManifest containing zero plaintext secret values.
func RedactInventory(inv *model.Inventory) (*model.SecretsManifest, error) {
	manifest := &model.SecretsManifest{
		SchemaVersion: model.SchemaVersion,
		GeneratedAt:   time.Now().UTC(),
	}

	redactPolicy := func(doc *model.PolicyDoc, loc string) error {
		if doc == nil || strings.TrimSpace(doc.XML) == "" {
			return nil
		}
		redacted, entries, err := redactPolicyXML(doc.XML, loc)
		if err != nil {
			return fmt.Errorf("redact policy %s: %w", loc, err)
		}
		doc.XML = redacted
		doc.SHA256 = sha256Hex(redacted)
		manifest.Entries = append(manifest.Entries, entries...)
		return nil
	}

	if err := redactPolicy(inv.GlobalPolicy, "global"); err != nil {
		return nil, err
	}
	for i := range inv.Workspaces {
		ws := &inv.Workspaces[i]
		if err := redactPolicy(ws.Policy, "workspace:"+ws.ID); err != nil {
			return nil, err
		}
	}
	for i := range inv.PolicyFragments {
		pf := &inv.PolicyFragments[i]
		if err := redactPolicy(pf, "fragment:"+pf.ID); err != nil {
			return nil, err
		}
	}
	for i := range inv.Products {
		p := &inv.Products[i]
		if err := redactPolicy(p.Policy, "product:"+p.ID); err != nil {
			return nil, err
		}
	}
	for i := range inv.APIs {
		api := &inv.APIs[i]
		if err := redactPolicy(api.Policy, "api:"+api.ID); err != nil {
			return nil, err
		}
		for j := range api.Operations {
			op := &api.Operations[j]
			if err := redactPolicy(op.Policy, "api:"+api.ID+"/op:"+op.ID); err != nil {
				return nil, err
			}
		}
	}

	// Scrub named values (always drop Value when Secret is true; also scan plain values).
	for i := range inv.NamedValues {
		nv := &inv.NamedValues[i]
		loc := "namedValue:" + nv.ID
		if nv.Workspace != "" {
			loc = "workspace:" + nv.Workspace + "/" + loc
		}
		if nv.KeyVaultSecretID != "" {
			nv.Secret = true
			nv.Value = ""
			manifest.Entries = append(manifest.Entries, model.SecretRefEntry{
				ID:               nv.ID,
				Kind:             "keyvault-secret",
				Location:         loc,
				KeyVaultSecretID: nv.KeyVaultSecretID,
				Reason:           "Key Vault-backed named value",
				TargetHint:       "secret-manager",
			})
			continue
		}
		if nv.Secret {
			nv.Value = ""
			manifest.Entries = append(manifest.Entries, model.SecretRefEntry{
				ID:         nv.ID,
				Kind:       "named-value",
				Location:   loc,
				Reason:     "APIM secret named value",
				TargetHint: "env-kvm",
			})
			continue
		}
		if strings.Contains(nv.Value, "@(") || strings.Contains(nv.Value, "@{") {
			nv.HasExpression = true
		}
		if isSensitiveName(nv.ID) || isSensitiveName(nv.DisplayName) {
			if strings.TrimSpace(nv.Value) != "" && !redactedRefRe.MatchString(nv.Value) {
				ph := placeholder(loc, nv.Value)
				nv.Value = ph
				manifest.Entries = append(manifest.Entries, model.SecretRefEntry{
					ID:          nv.ID,
					Kind:        "redacted-literal",
					Location:    loc,
					Placeholder: ph,
					Reason:      "plain named value matches sensitive naming pattern",
					TargetHint:  "env-kvm",
				})
				inv.Warnings = append(inv.Warnings, model.Warning{
					Code:      "SEC-NV-PLAIN",
					Severity:  "WARN",
					Subject:   loc,
					Message:   fmt.Sprintf("Named value %q is marked non-secret in APIM but matches a sensitive name; quarantined as placeholder.", nv.DisplayName),
					DocAnchor: "docs/reference/edge-cases.md#secret-redaction",
				})
				continue
			}
		}
		if cleaned, hits := scrubResidualSecrets(nv.Value, loc); len(hits) > 0 {
			nv.Value = cleaned
			manifest.Entries = append(manifest.Entries, hits...)
		}
	}

	for _, b := range inv.Backends {
		if b.HasCredentials {
			manifest.Entries = append(manifest.Entries, model.SecretRefEntry{
				ID:         b.ID,
				Kind:       "backend-credential",
				Location:   "backend:" + b.ID,
				Reason:     "APIM backend contains inline credential configuration",
				TargetHint: "secret-manager",
			})
		}
	}

	for i := range inv.Subscriptions {
		sub := &inv.Subscriptions[i]
		slot := model.SubscriptionSlot{
			ID:                 sub.ID,
			Workspace:          sub.Workspace,
			Scope:              sub.Scope,
			State:              sub.State,
			InvalidKeyDetected: sub.InvalidKeyDetected,
		}
		switch {
		case sub.IsMaster:
			slot.Action = "block-master"
			slot.Reason = "Built-in all-access master subscription must not be migrated blindly."
		case strings.EqualFold(sub.State, "rejected") || strings.EqualFold(sub.State, "cancelled") || strings.EqualFold(sub.State, "expired"):
			slot.Action = "skip-inactive"
			slot.Reason = "Inactive subscription; do not import key material."
		case sub.InvalidKeyDetected:
			slot.Action = "rotate-invalid-chars"
			slot.Reason = "Custom key violates Apigee allowed syntax [A-Za-z0-9_-] (max 2048 bytes)."
		case strings.EqualFold(sub.State, "suspended"):
			slot.Action = "revoke-before-bind"
			slot.Reason = "If migrated, revoke key before attaching API products."
		case strings.EqualFold(sub.State, "submitted"):
			slot.Action = "skip-inactive"
			slot.Reason = "Pending approval; recreate as pending request via manual-approval API Product."
		default:
			slot.Action = "migrate"
		}
		manifest.Subscriptions = append(manifest.Subscriptions, slot)
	}

	for i := range inv.APIs {
		inv.APIs[i].SourceSHA256 = computeAPISourceHash(&inv.APIs[i])
	}
	inv.RedactionCount = len(manifest.Entries)
	return manifest, nil
}

// IsValidApigeeKey reports whether k matches Apigee consumerKey syntax.
func IsValidApigeeKey(k string) bool {
	return len(k) >= 1 && len(k) <= 2048 && apigeeKeyRe.MatchString(k)
}

// StripOpenAPIExamples removes "example" and "examples" keys from an OpenAPI
// JSON document to prevent sample credentials or PII from leaking into exports.
func StripOpenAPIExamples(raw []byte) ([]byte, error) {
	var doc any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, err
	}
	cleaned := stripExamplesWalk(doc)
	return json.MarshalIndent(cleaned, "", "  ")
}

func stripExamplesWalk(v any) any {
	switch tv := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(tv))
		for k, val := range tv {
			if k == "example" || k == "examples" {
				continue
			}
			out[k] = stripExamplesWalk(val)
		}
		return out
	case []any:
		out := make([]any, len(tv))
		for i, val := range tv {
			out[i] = stripExamplesWalk(val)
		}
		return out
	default:
		return v
	}
}

func redactPolicyXML(rawXML, loc string) (string, []model.SecretRefEntry, error) {
	norm, err := NormalizePolicyXML(rawXML)
	if err != nil {
		return "", nil, err
	}
	var entries []model.SecretRefEntry
	var buf bytes.Buffer
	dec := xml.NewDecoder(strings.NewReader(norm))
	enc := xml.NewEncoder(&buf)

	type frame struct {
		local      string
		sensitive  bool
		insideKeys bool
	}
	var stack []frame

	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			cp := t.Copy()
			name := strings.ToLower(cp.Name.Local)
			parentSensitive := len(stack) > 0 && stack[len(stack)-1].sensitive
			parentKeys := len(stack) > 0 && stack[len(stack)-1].insideKeys

			// Redact sensitive attributes structurally.
			var targetName string
			for idx := range cp.Attr {
				an := strings.ToLower(cp.Attr[idx].Name.Local)
				av := cp.Attr[idx].Value
				if an == "name" {
					targetName = av
				}
				if name == "authentication-basic" && (an == "username" || an == "password") {
					if shouldRedactLiteral(av) {
						ph := placeholder(loc+"/basic/"+an, av)
						cp.Attr[idx].Value = ph
						entries = append(entries, model.SecretRefEntry{
							ID:          fmt.Sprintf("lit-%s", ph[len(ph)-14:len(ph)-2]),
							Kind:        "redacted-literal",
							Location:    loc + "/authentication-basic@" + an,
							Placeholder: ph,
							Reason:      "inline basic authentication credential",
							TargetHint:  "proxy-kvm",
						})
					}
					continue
				}
				if (an == "value" || an == "password" || an == "client-secret" || an == "key") && shouldRedactLiteral(av) {
					if isSensitiveName(an) || isSensitiveName(targetName) {
						ph := placeholder(loc+"/"+name+"@"+an, av)
						cp.Attr[idx].Value = ph
						entries = append(entries, model.SecretRefEntry{
							ID:          fmt.Sprintf("lit-%s", ph[len(ph)-14:len(ph)-2]),
							Kind:        "redacted-literal",
							Location:    loc + "/" + name + "@" + an,
							Placeholder: ph,
							Reason:      "sensitive attribute literal",
							TargetHint:  "proxy-kvm",
						})
						continue
					}
				}
				if cleaned, hits := scrubResidualSecrets(av, loc+"/"+name+"@"+an); len(hits) > 0 {
					cp.Attr[idx].Value = cleaned
					entries = append(entries, hits...)
				}
			}

			isSens := parentSensitive
			if (name == "set-header" || name == "set-query-parameter" || name == "check-header") && isSensitiveName(targetName) {
				isSens = true
			}
			insideKeys := parentKeys || name == "issuer-signing-keys" || name == "decryption-keys"
			stack = append(stack, frame{local: name, sensitive: isSens, insideKeys: insideKeys})
			if err := enc.EncodeToken(cp); err != nil {
				return "", nil, err
			}

		case xml.EndElement:
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
			if err := enc.EncodeToken(t); err != nil {
				return "", nil, err
			}

		case xml.CharData:
			text := string(t)
			trimmed := strings.TrimSpace(text)
			if trimmed != "" && len(stack) > 0 {
				top := stack[len(stack)-1]
				if (top.local == "value" && top.sensitive) || (top.local == "key" && top.insideKeys) {
					if shouldRedactLiteral(trimmed) {
						ph := placeholder(loc+"/"+top.local, trimmed)
						entries = append(entries, model.SecretRefEntry{
							ID:          fmt.Sprintf("lit-%s", ph[len(ph)-14:len(ph)-2]),
							Kind:        "redacted-literal",
							Location:    loc + "/" + top.local,
							Placeholder: ph,
							Reason:      "structural redaction of sensitive policy literal",
							TargetHint:  "proxy-kvm",
						})
						text = strings.Replace(text, trimmed, ph, 1)
					} else if cleaned, hits := scrubResidualSecrets(text, loc+"/"+top.local); len(hits) > 0 {
						text = cleaned
						entries = append(entries, hits...)
					}
				} else {
					if cleaned, hits := scrubResidualSecrets(text, loc+"/"+top.local); len(hits) > 0 {
						text = cleaned
						entries = append(entries, hits...)
					}
				}
			}
			if err := enc.EncodeToken(xml.CharData(text)); err != nil {
				return "", nil, err
			}

		case xml.Comment:
			if cleaned, hits := scrubResidualSecrets(string(t), loc+"/comment"); len(hits) > 0 {
				entries = append(entries, hits...)
				t = xml.Comment(cleaned)
			}
			if err := enc.EncodeToken(t); err != nil {
				return "", nil, err
			}

		default:
			if err := enc.EncodeToken(t); err != nil {
				return "", nil, err
			}
		}
	}
	if err := enc.Flush(); err != nil {
		return "", nil, err
	}
	return buf.String(), entries, nil
}

func scrubResidualSecrets(input, loc string) (string, []model.SecretRefEntry) {
	if strings.TrimSpace(input) == "" {
		return input, nil
	}
	out := input
	var entries []model.SecretRefEntry
	for _, pat := range residualSecretPatterns {
		out = pat.re.ReplaceAllStringFunc(out, func(match string) string {
			if redactedRefRe.MatchString(match) || namedValueRefRe.MatchString(match) {
				return match
			}
			ph := placeholder(loc+"/"+pat.name, match)
			entries = append(entries, model.SecretRefEntry{
				ID:          fmt.Sprintf("lit-%s", ph[len(ph)-14:len(ph)-2]),
				Kind:        "redacted-literal",
				Location:    loc,
				Placeholder: ph,
				Reason:      "matched secret pattern: " + pat.name,
				TargetHint:  "proxy-kvm",
			})
			if pat.name == "sas-signature" && (strings.HasPrefix(match, "?") || strings.HasPrefix(match, "&")) {
				return match[:1] + "sig=" + ph
			}
			if pat.name == "azure-account-key" {
				return "AccountKey=" + ph
			}
			if pat.name == "azure-shared-access-key" {
				return "SharedAccessKey=" + ph
			}
			if pat.name == "bearer-literal" {
				return "Bearer " + ph
			}
			return ph
		})
	}
	return out, entries
}

func isSensitiveName(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	if lower == "" {
		return false
	}
	for _, tok := range sensitiveNameTokens {
		if lower == tok {
			return true
		}
		// Avoid false positives for "code" as a substring (e.g. "country-code").
		if tok == "code" {
			continue
		}
		if strings.Contains(lower, tok) {
			return true
		}
	}
	return false
}

func shouldRedactLiteral(val string) bool {
	t := strings.TrimSpace(val)
	if t == "" {
		return false
	}
	if namedValueRefRe.MatchString(t) || redactedRefRe.MatchString(t) {
		return false
	}
	// Do not replace dynamic C# expressions structurally; residual regex still scans inside them.
	if strings.HasPrefix(t, "@(") || strings.HasPrefix(t, "@{") {
		return false
	}
	return true
}

func placeholder(loc, val string) string {
	h := sha256.Sum256([]byte(loc + "\x00" + val))
	return fmt.Sprintf("{{REDACTED_LITERAL:%s}}", hex.EncodeToString(h[:6]))
}

func sha256Hex(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}
