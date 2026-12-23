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
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/ra2085/apim-to-apigee-migration/internal/model"
)

// FromAPIOps reads an offline Azure/apiops (space-separated folders) or
// Azure/apiops-cli (camelCase folders) export directory into an Inventory and
// writes redacted specs, inventory.json, and secrets-manifest.json to outDir.
func FromAPIOps(inDir, outDir, serviceName string) (*model.Inventory, *model.SecretsManifest, error) {
	absIn, err := filepath.Abs(inDir)
	if err != nil {
		return nil, nil, err
	}
	if _, err := os.Stat(absIn); err != nil {
		return nil, nil, fmt.Errorf("input directory %q: %w", inDir, err)
	}
	if serviceName == "" {
		serviceName = filepath.Base(absIn)
	}
	if err := os.MkdirAll(filepath.Join(outDir, "specs"), 0o755); err != nil {
		return nil, nil, err
	}

	inv := &model.Inventory{
		SchemaVersion:            model.SchemaVersion,
		ExtractedAt:              time.Now().UTC(),
		ValidatedAgainstLiveAPIM: false,
		Source: model.SourceInfo{
			Kind:        "apiops",
			ServiceName: serviceName,
			InputPath:   inDir,
			IsOffline:   true,
		},
		Service: model.ServiceMetadata{
			Name: serviceName,
		},
	}

	var seenLegacy, seenCLI bool

	if err := readAPIOpsScope(absIn, outDir, "", inv, &seenLegacy, &seenCLI); err != nil {
		return nil, nil, err
	}

	// Read optional workspaces/<ws>/...
	wsRoot := filepath.Join(absIn, "workspaces")
	if entries, err := os.ReadDir(wsRoot); err == nil {
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			wsID := e.Name()
			if err := SafeID(wsID); err != nil {
				return nil, nil, fmt.Errorf("workspace %q: %w", wsID, err)
			}
			ws := model.Workspace{ID: wsID, DisplayName: wsID}
			wsDir := filepath.Join(wsRoot, wsID)
			if p, err := readPolicyFile(filepath.Join(wsDir, "policy.xml"), "workspace", wsID, wsID); err != nil {
				return nil, nil, err
			} else if p != nil {
				ws.Policy = p
			}
			inv.Workspaces = append(inv.Workspaces, ws)
			if err := readAPIOpsScope(wsDir, outDir, wsID, inv, &seenLegacy, &seenCLI); err != nil {
				return nil, nil, err
			}
		}
	}

	switch {
	case seenLegacy && seenCLI:
		inv.Source.Layout = "mixed"
	case seenLegacy:
		inv.Source.Layout = "apiops-legacy"
	default:
		inv.Source.Layout = "apiops-cli"
	}

	linkProductAndGatewayRefs(inv)
	sortInventory(inv)

	manifest, err := RedactInventory(inv)
	if err != nil {
		return nil, nil, err
	}
	if err := WriteOutputs(outDir, inv, manifest); err != nil {
		return nil, nil, err
	}
	return inv, manifest, nil
}

func readAPIOpsScope(root, outDir, workspace string, inv *model.Inventory, seenLegacy, seenCLI *bool) error {
	if workspace == "" {
		if p, err := readPolicyFile(filepath.Join(root, "policy.xml"), "global", "global", ""); err != nil {
			return err
		} else if p != nil {
			inv.GlobalPolicy = p
		}
	}

	// Version sets
	if dir, kind := resolveAliasDir(root, "versionSets", "version sets"); dir != "" {
		markLayout(kind, seenLegacy, seenCLI)
		if err := forEachSubdir(dir, func(id, sub string) error {
			var raw struct {
				Properties struct {
					DisplayName      string `json:"displayName"`
					VersioningScheme string `json:"versioningScheme"`
					VersionQueryName string `json:"versionQueryName"`
					VersionHeader    string `json:"versionHeaderName"`
				} `json:"properties"`
			}
			_ = readJSONIfExists(filepath.Join(sub, "versionSetInformation.json"), &raw)
			dn := raw.Properties.DisplayName
			if dn == "" {
				dn = id
			}
			inv.VersionSets = append(inv.VersionSets, model.VersionSet{
				ID:               id,
				Workspace:        workspace,
				DisplayName:      dn,
				VersioningScheme: raw.Properties.VersioningScheme,
				VersionQueryName: raw.Properties.VersionQueryName,
				VersionHeader:    raw.Properties.VersionHeader,
			})
			return nil
		}); err != nil {
			return err
		}
	}

	// Policy fragments
	if dir, kind := resolveAliasDir(root, "policyFragments", "policy fragments"); dir != "" {
		markLayout(kind, seenLegacy, seenCLI)
		if err := forEachSubdir(dir, func(id, sub string) error {
			p, err := readPolicyFile(filepath.Join(sub, "policy.xml"), "fragment", id, workspace)
			if err != nil {
				return err
			}
			if p != nil {
				inv.PolicyFragments = append(inv.PolicyFragments, *p)
			}
			return nil
		}); err != nil {
			return err
		}
	}

	// Named values
	if dir, kind := resolveAliasDir(root, "namedValues", "named values"); dir != "" {
		markLayout(kind, seenLegacy, seenCLI)
		if err := forEachSubdir(dir, func(id, sub string) error {
			var raw struct {
				Properties struct {
					DisplayName string   `json:"displayName"`
					Secret      bool     `json:"secret"`
					Value       string   `json:"value"`
					Tags        []string `json:"tags"`
					KeyVault    *struct {
						SecretIdentifier string `json:"secretIdentifier"`
						IdentityClientID string `json:"identityClientId"`
					} `json:"keyVault"`
				} `json:"properties"`
			}
			_ = readJSONIfExists(filepath.Join(sub, "namedValueInformation.json"), &raw)
			nv := model.NamedValue{
				ID:          id,
				Workspace:   workspace,
				DisplayName: fallback(raw.Properties.DisplayName, id),
				Secret:      raw.Properties.Secret,
				Tags:        raw.Properties.Tags,
			}
			if raw.Properties.KeyVault != nil {
				nv.KeyVaultSecretID = raw.Properties.KeyVault.SecretIdentifier
				nv.IdentityClientID = raw.Properties.KeyVault.IdentityClientID
				nv.Secret = true
			}
			if !nv.Secret {
				nv.Value = raw.Properties.Value
			}
			inv.NamedValues = append(inv.NamedValues, nv)
			return nil
		}); err != nil {
			return err
		}
	}

	// Backends
	if err := forEachSubdir(filepath.Join(root, "backends"), func(id, sub string) error {
		var raw struct {
			Properties struct {
				Type           string         `json:"type"`
				Protocol       string         `json:"protocol"`
				URL            string         `json:"url"`
				Credentials    map[string]any `json:"credentials"`
				CircuitBreaker map[string]any `json:"circuitBreaker"`
				TLS            *struct {
					ValidateChain *bool `json:"validateCertificateChain"`
					ValidateName  *bool `json:"validateCertificateName"`
				} `json:"tls"`
				Pool *struct {
					Services []struct {
						ID       string `json:"id"`
						Priority int    `json:"priority"`
					} `json:"services"`
				} `json:"pool"`
			} `json:"properties"`
		}
		_ = readJSONIfExists(filepath.Join(sub, "backendInformation.json"), &raw)
		b := model.Backend{
			ID:                id,
			Workspace:         workspace,
			Type:              fallback(raw.Properties.Type, "Single"),
			Protocol:          raw.Properties.Protocol,
			URL:               raw.Properties.URL,
			HasCredentials:    len(raw.Properties.Credentials) > 0,
			HasCircuitBreaker: len(raw.Properties.CircuitBreaker) > 0,
		}
		if raw.Properties.TLS != nil {
			b.ValidateCertChain = raw.Properties.TLS.ValidateChain
			b.ValidateCertName = raw.Properties.TLS.ValidateName
		}
		if raw.Properties.Pool != nil {
			tiers := map[int]struct{}{}
			for _, s := range raw.Properties.Pool.Services {
				b.PoolMembers = append(b.PoolMembers, s.ID)
				tiers[s.Priority] = struct{}{}
			}
			b.PoolPriorityTiers = len(tiers)
		}
		inv.Backends = append(inv.Backends, b)
		return nil
	}); err != nil {
		return err
	}

	// Products
	if err := forEachSubdir(filepath.Join(root, "products"), func(id, sub string) error {
		var raw struct {
			Properties struct {
				DisplayName          string `json:"displayName"`
				Description          string `json:"description"`
				SubscriptionRequired *bool  `json:"subscriptionRequired"`
				ApprovalRequired     bool   `json:"approvalRequired"`
				State                string `json:"state"`
			} `json:"properties"`
		}
		_ = readJSONIfExists(filepath.Join(sub, "productInformation.json"), &raw)
		subReq := true
		if raw.Properties.SubscriptionRequired != nil {
			subReq = *raw.Properties.SubscriptionRequired
		}
		p := model.Product{
			ID:                   id,
			Workspace:            workspace,
			DisplayName:          fallback(raw.Properties.DisplayName, id),
			Description:          raw.Properties.Description,
			SubscriptionRequired: subReq,
			ApprovalRequired:     raw.Properties.ApprovalRequired,
			State:                raw.Properties.State,
		}
		var apiLinks []struct {
			Name string `json:"name"`
		}
		if err := readJSONIfExists(filepath.Join(sub, "apis.json"), &apiLinks); err == nil {
			for _, l := range apiLinks {
				if l.Name != "" {
					p.APIs = append(p.APIs, stripRevSuffix(l.Name))
				}
			}
		}
		if pol, err := readPolicyFile(filepath.Join(sub, "policy.xml"), "product", id, workspace); err != nil {
			return err
		} else {
			p.Policy = pol
		}
		inv.Products = append(inv.Products, p)
		return nil
	}); err != nil {
		return err
	}

	// Gateways
	if err := forEachSubdir(filepath.Join(root, "gateways"), func(id, sub string) error {
		var raw struct {
			Properties struct {
				Description  string `json:"description"`
				LocationData *struct {
					Name string `json:"name"`
				} `json:"locationData"`
			} `json:"properties"`
		}
		_ = readJSONIfExists(filepath.Join(sub, "gatewayInformation.json"), &raw)
		gw := model.Gateway{ID: id, Description: raw.Properties.Description}
		if raw.Properties.LocationData != nil {
			gw.Location = raw.Properties.LocationData.Name
		}
		var apiLinks []struct {
			Name string `json:"name"`
		}
		if err := readJSONIfExists(filepath.Join(sub, "apis.json"), &apiLinks); err == nil {
			for _, l := range apiLinks {
				if l.Name != "" {
					gw.APIs = append(gw.APIs, stripRevSuffix(l.Name))
				}
			}
		}
		inv.Gateways = append(inv.Gateways, gw)
		return nil
	}); err != nil {
		return err
	}

	// Subscriptions (metadata only; never copy primaryKey/secondaryKey or owner email).
	if err := forEachSubdir(filepath.Join(root, "subscriptions"), func(id, sub string) error {
		var raw struct {
			Properties struct {
				Scope              string `json:"scope"`
				State              string `json:"state"`
				OwnerID            string `json:"ownerId"`
				AllowTracing       bool   `json:"allowTracing"`
				ExpirationDate     string `json:"expirationDate"`
				PrimaryKey         string `json:"primaryKey"`
				SecondaryKey       string `json:"secondaryKey"`
				CustomKeyHint      string `json:"customKeyHint"`
				InvalidKeyDetected bool   `json:"invalidKeyDetected"`
			} `json:"properties"`
		}
		_ = readJSONIfExists(filepath.Join(sub, "subscriptionInformation.json"), &raw)
		invalid := raw.Properties.InvalidKeyDetected || raw.Properties.CustomKeyHint == "invalid-chars"
		if raw.Properties.PrimaryKey != "" && !IsValidApigeeKey(raw.Properties.PrimaryKey) {
			invalid = true
		}
		if raw.Properties.SecondaryKey != "" && !IsValidApigeeKey(raw.Properties.SecondaryKey) {
			invalid = true
		}
		ownerRef := ""
		if raw.Properties.OwnerID != "" {
			ownerRef = "owner-" + sha256Hex(raw.Properties.OwnerID)[:12]
		}
		inv.Subscriptions = append(inv.Subscriptions, model.Subscription{
			ID:                 id,
			Workspace:          workspace,
			Scope:              raw.Properties.Scope,
			State:              fallback(raw.Properties.State, "active"),
			OwnerRef:           ownerRef,
			IsMaster:           strings.EqualFold(id, "master"),
			AllowTracing:       raw.Properties.AllowTracing,
			ExpirationDate:     raw.Properties.ExpirationDate,
			CustomKeyHint:      raw.Properties.CustomKeyHint,
			InvalidKeyDetected: invalid,
		})
		return nil
	}); err != nil {
		return err
	}

	// APIs
	return forEachSubdir(filepath.Join(root, "apis"), func(dirID, sub string) error {
		var raw struct {
			Properties struct {
				DisplayName               string   `json:"displayName"`
				Description               string   `json:"description"`
				Path                      string   `json:"path"`
				ServiceURL                string   `json:"serviceUrl"`
				Type                      string   `json:"type"`
				APIType                   string   `json:"apiType"`
				Protocols                 []string `json:"protocols"`
				APIRevision               string   `json:"apiRevision"`
				IsCurrent                 *bool    `json:"isCurrent"`
				APIVersion                string   `json:"apiVersion"`
				APIVersionSetID           string   `json:"apiVersionSetId"`
				SubscriptionRequired      *bool    `json:"subscriptionRequired"`
				SubscriptionKeyParamNames *struct {
					Header string `json:"header"`
					Query  string `json:"query"`
				} `json:"subscriptionKeyParameterNames"`
				APIVersionSet *struct {
					VersioningScheme string `json:"versioningScheme"`
				} `json:"apiVersionSet"`
				IsSOAPToREST          bool     `json:"isSoapToRest"`
				IsSyntheticGraphQL    bool     `json:"isSyntheticGraphql"`
				SelfHostedOnly        bool     `json:"selfHostedOnly"`
				EstimatedMaxPayloadMB float64  `json:"estimatedMaxPayloadMb"`
				Tags                  []string `json:"tags"`
			} `json:"properties"`
		}
		_ = readJSONIfExists(filepath.Join(sub, "apiInformation.json"), &raw)
		isCurrent := true
		if raw.Properties.IsCurrent != nil {
			isCurrent = *raw.Properties.IsCurrent
		}
		subReq := true
		if raw.Properties.SubscriptionRequired != nil {
			subReq = *raw.Properties.SubscriptionRequired
		}
		apiType := strings.ToLower(fallback(raw.Properties.APIType, fallback(raw.Properties.Type, "http")))
		baseID := stripRevSuffix(dirID)
		rev := fallback(raw.Properties.APIRevision, extractRevSuffix(dirID))

		if !isCurrent {
			// Record non-current revision on matching API if present, else note via warning.
			inv.Warnings = append(inv.Warnings, model.Warning{
				Code:      "API-NONCURRENT-REV",
				Severity:  "INFO",
				Subject:   "api:" + dirID,
				Message:   fmt.Sprintf("Skipped non-current revision %q (%s); only current revisions are scaffolded by default.", dirID, rev),
				DocAnchor: "docs/reference/edge-cases.md#revisions",
			})
			return nil
		}

		api := model.API{
			ID:                    baseID,
			Workspace:             workspace,
			DisplayName:           fallback(raw.Properties.DisplayName, baseID),
			Description:           raw.Properties.Description,
			Path:                  raw.Properties.Path,
			ServiceURL:            raw.Properties.ServiceURL,
			Type:                  apiType,
			Protocols:             raw.Properties.Protocols,
			Revision:              fallback(rev, "1"),
			IsCurrent:             true,
			APIVersion:            raw.Properties.APIVersion,
			APIVersionSetID:       raw.Properties.APIVersionSetID,
			SubscriptionRequired:  subReq,
			IsSOAPToREST:          raw.Properties.IsSOAPToREST,
			IsSyntheticGraphQL:    raw.Properties.IsSyntheticGraphQL,
			EstimatedMaxPayloadMB: raw.Properties.EstimatedMaxPayloadMB,
			Tags:                  raw.Properties.Tags,
			ResourceURI:           fmt.Sprintf("apim2apigee://mock/%s/apis/%s", inv.Service.Name, scopedID(workspace, baseID)),
		}
		if !raw.Properties.SelfHostedOnly {
			api.Gateways = []string{"managed"}
		}
		if raw.Properties.SubscriptionKeyParamNames != nil {
			api.SubscriptionKeyHeaderName = raw.Properties.SubscriptionKeyParamNames.Header
			api.SubscriptionKeyQueryName = raw.Properties.SubscriptionKeyParamNames.Query
		}
		if raw.Properties.APIVersionSet != nil {
			api.VersioningScheme = raw.Properties.APIVersionSet.VersioningScheme
		}
		if pol, err := readPolicyFile(filepath.Join(sub, "policy.xml"), "api", baseID, workspace); err != nil {
			return err
		} else {
			api.Policy = pol
		}
		if spec, err := copySpecIfExists(sub, outDir, scopedID(workspace, baseID)); err != nil {
			return err
		} else {
			api.Spec = spec
		}

		// Operations
		if err := forEachSubdir(filepath.Join(sub, "operations"), func(opID, opDir string) error {
			var opRaw struct {
				Properties struct {
					DisplayName string `json:"displayName"`
					Method      string `json:"method"`
					URLTemplate string `json:"urlTemplate"`
				} `json:"properties"`
			}
			_ = readJSONIfExists(filepath.Join(opDir, "operationInformation.json"), &opRaw)
			op := model.Operation{
				ID:          opID,
				DisplayName: opRaw.Properties.DisplayName,
				Method:      opRaw.Properties.Method,
				URLTemplate: opRaw.Properties.URLTemplate,
			}
			if pol, err := readPolicyFile(filepath.Join(opDir, "policy.xml"), "operation", opID, workspace); err != nil {
				return err
			} else {
				op.Policy = pol
			}
			api.Operations = append(api.Operations, op)
			return nil
		}); err != nil {
			return err
		}

		api.SourceSHA256 = computeAPISourceHash(&api)
		inv.APIs = append(inv.APIs, api)
		return nil
	})
}

func resolveAliasDir(root, cliName, legacyName string) (string, string) {
	if fi, err := os.Stat(filepath.Join(root, cliName)); err == nil && fi.IsDir() {
		return filepath.Join(root, cliName), "cli"
	}
	if fi, err := os.Stat(filepath.Join(root, legacyName)); err == nil && fi.IsDir() {
		return filepath.Join(root, legacyName), "legacy"
	}
	return "", ""
}

func markLayout(kind string, seenLegacy, seenCLI *bool) {
	if kind == "legacy" {
		*seenLegacy = true
	} else if kind == "cli" {
		*seenCLI = true
	}
}

func forEachSubdir(dir string, fn func(id, path string) error) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if err := SafeID(e.Name()); err != nil {
			return fmt.Errorf("in %s: %w", dir, err)
		}
		if err := fn(e.Name(), filepath.Join(dir, e.Name())); err != nil {
			return err
		}
	}
	return nil
}

func readJSONIfExists(path string, out any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return nil
	}
	return json.Unmarshal(data, out)
}

func readPolicyFile(path, scope, id, workspace string) (*model.PolicyDoc, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	norm, err := NormalizePolicyXML(string(data))
	if err != nil {
		return nil, fmt.Errorf("normalize %s: %w", path, err)
	}
	if norm == "" {
		return nil, nil
	}
	return &model.PolicyDoc{
		ID:        id,
		Scope:     scope,
		Workspace: workspace,
		XML:       norm,
		SHA256:    sha256Hex(norm),
	}, nil
}

func copySpecIfExists(apiDir, outDir, safeKey string) (*model.SpecRef, error) {
	candidates := []struct {
		file      string
		format    string
		mediaType string
		ext       string
		isYAML    bool
	}{
		{"specification.json", "openapi", "application/json", ".json", false},
		{"specification.yaml", "openapi", "application/yaml", ".yaml", true},
		{"specification.yml", "openapi", "application/yaml", ".yaml", true},
		{"specification.wsdl", "wsdl", "application/wsdl+xml", ".wsdl", false},
		{"specification.graphql", "graphql", "application/graphql", ".graphql", false},
		{"specification.proto", "proto", "text/plain", ".proto", false},
	}
	for _, c := range candidates {
		src := filepath.Join(apiDir, c.file)
		data, err := os.ReadFile(src)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, err
		}
		if c.format == "openapi" && !c.isYAML {
			if stripped, err := StripOpenAPIExamples(data); err == nil {
				data = stripped
			}
		}
		rel := filepath.ToSlash(filepath.Join("specs", safeKey+c.ext))
		dst := filepath.Join(outDir, rel)
		if err := os.WriteFile(dst, data, 0o644); err != nil {
			return nil, err
		}
		return &model.SpecRef{
			Format:      c.format,
			MediaType:   c.mediaType,
			Relative:    rel,
			SizeBytes:   int64(len(data)),
			IsYAML:      c.isYAML,
			IsOpenAPI31: detectOpenAPI31(data),
			SHA256:      sha256Hex(string(data)),
		}, nil
	}
	return nil, nil
}

func detectOpenAPI31(data []byte) bool {
	head := data
	if len(head) > 4096 {
		head = head[:4096]
	}
	s := string(head)
	return strings.Contains(s, `"openapi": "3.1`) ||
		strings.Contains(s, `"openapi":"3.1`) ||
		strings.Contains(s, "openapi: 3.1") ||
		strings.Contains(s, "openapi: '3.1") ||
		strings.Contains(s, `openapi: "3.1`)
}

func linkProductAndGatewayRefs(inv *model.Inventory) {
	for i := range inv.APIs {
		api := &inv.APIs[i]
		for _, p := range inv.Products {
			if p.Workspace != api.Workspace {
				continue
			}
			for _, ref := range p.APIs {
				if strings.EqualFold(ref, api.ID) {
					api.Products = append(api.Products, p.ID)
					break
				}
			}
		}
		for _, gw := range inv.Gateways {
			for _, ref := range gw.APIs {
				if strings.EqualFold(ref, api.ID) {
					api.Gateways = append(api.Gateways, gw.ID)
					break
				}
			}
		}
		// Copy versioning scheme from version set if linked.
		if api.APIVersionSetID != "" && api.VersioningScheme == "" {
			for _, vs := range inv.VersionSets {
				if vs.ID == api.APIVersionSetID || strings.HasSuffix(api.APIVersionSetID, "/"+vs.ID) {
					api.VersioningScheme = vs.VersioningScheme
					break
				}
			}
		}
	}
}

func sortInventory(inv *model.Inventory) {
	sort.Slice(inv.APIs, func(i, j int) bool {
		if inv.APIs[i].Workspace != inv.APIs[j].Workspace {
			return inv.APIs[i].Workspace < inv.APIs[j].Workspace
		}
		return inv.APIs[i].ID < inv.APIs[j].ID
	})
	sort.Slice(inv.Products, func(i, j int) bool { return inv.Products[i].ID < inv.Products[j].ID })
	sort.Slice(inv.Backends, func(i, j int) bool { return inv.Backends[i].ID < inv.Backends[j].ID })
	sort.Slice(inv.NamedValues, func(i, j int) bool { return inv.NamedValues[i].ID < inv.NamedValues[j].ID })
	sort.Slice(inv.PolicyFragments, func(i, j int) bool { return inv.PolicyFragments[i].ID < inv.PolicyFragments[j].ID })
	sort.Slice(inv.Subscriptions, func(i, j int) bool { return inv.Subscriptions[i].ID < inv.Subscriptions[j].ID })
	sort.Slice(inv.Workspaces, func(i, j int) bool { return inv.Workspaces[i].ID < inv.Workspaces[j].ID })
}

// WriteOutputs persists inventory.json and secrets-manifest.json into outDir.
func WriteOutputs(outDir string, inv *model.Inventory, manifest *model.SecretsManifest) error {
	invBytes, err := json.MarshalIndent(inv, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(outDir, "inventory.json"), invBytes, 0o644); err != nil {
		return err
	}
	manBytes, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(outDir, "secrets-manifest.json"), manBytes, 0o644)
}

func stripRevSuffix(id string) string {
	lower := strings.ToLower(id)
	if idx := strings.Index(lower, ";rev="); idx >= 0 {
		return id[:idx]
	}
	return id
}

func extractRevSuffix(id string) string {
	lower := strings.ToLower(id)
	if idx := strings.Index(lower, ";rev="); idx >= 0 {
		return id[idx+5:]
	}
	return ""
}

func scopedID(workspace, id string) string {
	if workspace == "" {
		return id
	}
	return workspace + "__" + id
}

func fallback(v, def string) string {
	if strings.TrimSpace(v) != "" {
		return v
	}
	return def
}

func computeAPISourceHash(api *model.API) string {
	var b strings.Builder
	b.WriteString(api.ID)
	b.WriteByte('|')
	b.WriteString(api.Path)
	b.WriteByte('|')
	b.WriteString(api.ServiceURL)
	b.WriteByte('|')
	b.WriteString(api.Type)
	b.WriteByte('|')
	b.WriteString(api.Revision)
	if api.Policy != nil {
		b.WriteByte('|')
		b.WriteString(api.Policy.SHA256)
	}
	if api.Spec != nil {
		b.WriteByte('|')
		b.WriteString(api.Spec.SHA256)
	}
	for _, op := range api.Operations {
		b.WriteByte('|')
		b.WriteString(op.ID)
		if op.Policy != nil {
			b.WriteByte(':')
			b.WriteString(op.Policy.SHA256)
		}
	}
	return sha256Hex(b.String())
}
