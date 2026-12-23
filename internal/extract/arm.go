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
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ra2085/apim-to-apigee-migration/internal/model"
	"github.com/ra2085/apim-to-apigee-migration/internal/rest"
)

// DefaultARMVersion is the pinned stable Azure APIM ARM API version.
const DefaultARMVersion = "2024-05-01"

// ARMConfig configures read-only extraction from Azure ARM.
// This extractor never invokes :listSecrets or :listValue endpoints.
type ARMConfig struct {
	Endpoint       string
	APIVersion     string
	SubscriptionID string
	ResourceGroup  string
	ServiceName    string
	OutDir         string
}

type armPage struct {
	Value    []json.RawMessage `json:"value"`
	NextLink string            `json:"nextLink"`
}

// FromARM performs read-only metadata extraction from an Azure APIM instance.
func FromARM(ctx context.Context, client *rest.Client, cfg ARMConfig) (*model.Inventory, *model.SecretsManifest, error) {
	base, err := rest.NormalizeBaseURL(fallback(cfg.Endpoint, rest.DefaultARMEndpoint))
	if err != nil {
		return nil, nil, err
	}
	for _, pair := range [][2]string{
		{"subscription-id", cfg.SubscriptionID},
		{"resource-group", cfg.ResourceGroup},
		{"service-name", cfg.ServiceName},
	} {
		if err := SafeID(pair[1]); err != nil {
			return nil, nil, fmt.Errorf("invalid %s: %w", pair[0], err)
		}
	}
	apiVer := fallback(cfg.APIVersion, DefaultARMVersion)
	if err := os.MkdirAll(filepath.Join(cfg.OutDir, "specs"), 0o755); err != nil {
		return nil, nil, err
	}

	svcPrefix := fmt.Sprintf("%s/subscriptions/%s/resourceGroups/%s/providers/Microsoft.ApiManagement/service/%s",
		base, url.PathEscape(cfg.SubscriptionID), url.PathEscape(cfg.ResourceGroup), url.PathEscape(cfg.ServiceName))

	inv := &model.Inventory{
		SchemaVersion:            model.SchemaVersion,
		ExtractedAt:              time.Now().UTC(),
		ValidatedAgainstLiveAPIM: true,
		Source: model.SourceInfo{
			Kind:           "arm",
			APIVersion:     apiVer,
			SubscriptionID: cfg.SubscriptionID,
			ResourceGroup:  cfg.ResourceGroup,
			ServiceName:    cfg.ServiceName,
			IsOffline:      false,
		},
		Service: model.ServiceMetadata{Name: cfg.ServiceName},
	}

	// Service metadata
	var svcResp struct {
		SKU *struct {
			Name string `json:"name"`
		} `json:"sku"`
		Properties struct {
			GatewayURL             string `json:"gatewayUrl"`
			VirtualNetworkType     string `json:"virtualNetworkType"`
			PublicNetworkAccess    string `json:"publicNetworkAccess"`
			HostnameConfigurations []struct {
				Type                       string `json:"type"`
				HostName                   string `json:"hostName"`
				CertificateSource          string `json:"certificateSource"`
				KeyVaultID                 string `json:"keyVaultId"`
				NegotiateClientCertificate bool   `json:"negotiateClientCertificate"`
			} `json:"hostnameConfigurations"`
		} `json:"properties"`
	}
	if err := client.DoJSON(ctx, "GET", withAPIVersion(svcPrefix, apiVer), nil, &svcResp); err != nil {
		return nil, nil, fmt.Errorf("get APIM service: %w", err)
	}
	if svcResp.SKU != nil {
		inv.Service.SKU = svcResp.SKU.Name
	}
	inv.Service.GatewayURL = svcResp.Properties.GatewayURL
	inv.Service.VirtualNetworkType = svcResp.Properties.VirtualNetworkType
	inv.Service.PublicNetworkAccess = svcResp.Properties.PublicNetworkAccess
	for _, h := range svcResp.Properties.HostnameConfigurations {
		inv.Service.Hostnames = append(inv.Service.Hostnames, model.HostnameConfig{
			Type:                       h.Type,
			HostName:                   h.HostName,
			CertificateSource:          h.CertificateSource,
			KeyVaultID:                 h.KeyVaultID,
			NegotiateClientCertificate: h.NegotiateClientCertificate,
		})
	}

	if err := extractARMScope(ctx, client, base, svcPrefix, apiVer, cfg, "", inv); err != nil {
		return nil, nil, err
	}

	// Explicitly enumerate workspaces (omitted by top-level ARM LIST calls).
	wsItems, err := listAllARM(ctx, client, base, withAPIVersion(svcPrefix+"/workspaces", apiVer))
	if err != nil {
		if !rest.IsNotFound(err) && !rest.IsForbidden(err) {
			return nil, nil, fmt.Errorf("list workspaces: %w", err)
		}
	} else {
		for _, raw := range wsItems {
			var item struct {
				Name       string `json:"name"`
				Properties struct {
					DisplayName string `json:"displayName"`
				} `json:"properties"`
			}
			if err := json.Unmarshal(raw, &item); err != nil || SafeID(item.Name) != nil {
				continue
			}
			wsPrefix := svcPrefix + "/workspaces/" + url.PathEscape(item.Name)
			ws := model.Workspace{ID: item.Name, DisplayName: fallback(item.Properties.DisplayName, item.Name)}
			if pol, err := getARMPolicy(ctx, client, wsPrefix, apiVer, "workspace", item.Name, item.Name); err != nil {
				return nil, nil, err
			} else {
				ws.Policy = pol
			}
			inv.Workspaces = append(inv.Workspaces, ws)
			if err := extractARMScope(ctx, client, base, wsPrefix, apiVer, cfg, item.Name, inv); err != nil {
				return nil, nil, err
			}
		}
	}

	linkProductAndGatewayRefs(inv)
	sortInventory(inv)

	manifest, err := RedactInventory(inv)
	if err != nil {
		return nil, nil, err
	}
	if err := WriteOutputs(cfg.OutDir, inv, manifest); err != nil {
		return nil, nil, err
	}
	return inv, manifest, nil
}

func extractARMScope(ctx context.Context, client *rest.Client, base, prefix, apiVer string, cfg ARMConfig, workspace string, inv *model.Inventory) error {
	if workspace == "" {
		pol, err := getARMPolicy(ctx, client, prefix, apiVer, "global", "global", "")
		if err != nil {
			return err
		}
		inv.GlobalPolicy = pol
	}

	// Version sets
	if items, err := listAllARM(ctx, client, base, withAPIVersion(prefix+"/apiVersionSets", apiVer)); err == nil {
		for _, raw := range items {
			var it struct {
				Name       string `json:"name"`
				Properties struct {
					DisplayName      string `json:"displayName"`
					VersioningScheme string `json:"versioningScheme"`
					VersionQueryName string `json:"versionQueryName"`
					VersionHeader    string `json:"versionHeaderName"`
				} `json:"properties"`
			}
			if json.Unmarshal(raw, &it) == nil && SafeID(it.Name) == nil {
				inv.VersionSets = append(inv.VersionSets, model.VersionSet{
					ID:               it.Name,
					Workspace:        workspace,
					DisplayName:      fallback(it.Properties.DisplayName, it.Name),
					VersioningScheme: it.Properties.VersioningScheme,
					VersionQueryName: it.Properties.VersionQueryName,
					VersionHeader:    it.Properties.VersionHeader,
				})
			}
		}
	}

	// Policy fragments
	if items, err := listAllARM(ctx, client, base, withAPIVersion(prefix+"/policyFragments?format=xml", apiVer)); err == nil {
		for _, raw := range items {
			var it struct {
				Name       string `json:"name"`
				Properties struct {
					Value string `json:"value"`
				} `json:"properties"`
			}
			if json.Unmarshal(raw, &it) == nil && SafeID(it.Name) == nil && it.Properties.Value != "" {
				norm, err := NormalizePolicyXML(it.Properties.Value)
				if err != nil {
					return fmt.Errorf("fragment %s: %w", it.Name, err)
				}
				inv.PolicyFragments = append(inv.PolicyFragments, model.PolicyDoc{
					ID:        it.Name,
					Scope:     "fragment",
					Workspace: workspace,
					XML:       norm,
					SHA256:    sha256Hex(norm),
				})
			}
		}
	}

	// Named values (never call :listValue)
	if items, err := listAllARM(ctx, client, base, withAPIVersion(prefix+"/namedValues", apiVer)); err == nil {
		for _, raw := range items {
			var it struct {
				Name       string `json:"name"`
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
			if json.Unmarshal(raw, &it) == nil && SafeID(it.Name) == nil {
				nv := model.NamedValue{
					ID:          it.Name,
					Workspace:   workspace,
					DisplayName: fallback(it.Properties.DisplayName, it.Name),
					Secret:      it.Properties.Secret,
					Tags:        it.Properties.Tags,
				}
				if it.Properties.KeyVault != nil {
					nv.KeyVaultSecretID = it.Properties.KeyVault.SecretIdentifier
					nv.IdentityClientID = it.Properties.KeyVault.IdentityClientID
					nv.Secret = true
				}
				if !nv.Secret {
					nv.Value = it.Properties.Value
				}
				inv.NamedValues = append(inv.NamedValues, nv)
			}
		}
	}

	// Backends
	if items, err := listAllARM(ctx, client, base, withAPIVersion(prefix+"/backends", apiVer)); err == nil {
		for _, raw := range items {
			var it struct {
				Name       string `json:"name"`
				Properties struct {
					Type           string         `json:"type"`
					Protocol       string         `json:"protocol"`
					URL            string         `json:"url"`
					Credentials    map[string]any `json:"credentials"`
					CircuitBreaker map[string]any `json:"circuitBreaker"`
				} `json:"properties"`
			}
			if json.Unmarshal(raw, &it) == nil && SafeID(it.Name) == nil {
				inv.Backends = append(inv.Backends, model.Backend{
					ID:                it.Name,
					Workspace:         workspace,
					Type:              fallback(it.Properties.Type, "Single"),
					Protocol:          it.Properties.Protocol,
					URL:               it.Properties.URL,
					HasCredentials:    len(it.Properties.Credentials) > 0,
					HasCircuitBreaker: len(it.Properties.CircuitBreaker) > 0,
				})
			}
		}
	}

	// Products
	if items, err := listAllARM(ctx, client, base, withAPIVersion(prefix+"/products", apiVer)); err == nil {
		for _, raw := range items {
			var it struct {
				Name       string `json:"name"`
				Properties struct {
					DisplayName          string `json:"displayName"`
					Description          string `json:"description"`
					SubscriptionRequired *bool  `json:"subscriptionRequired"`
					ApprovalRequired     bool   `json:"approvalRequired"`
					State                string `json:"state"`
				} `json:"properties"`
			}
			if json.Unmarshal(raw, &it) != nil || SafeID(it.Name) != nil {
				continue
			}
			subReq := true
			if it.Properties.SubscriptionRequired != nil {
				subReq = *it.Properties.SubscriptionRequired
			}
			p := model.Product{
				ID:                   it.Name,
				Workspace:            workspace,
				DisplayName:          fallback(it.Properties.DisplayName, it.Name),
				Description:          it.Properties.Description,
				SubscriptionRequired: subReq,
				ApprovalRequired:     it.Properties.ApprovalRequired,
				State:                it.Properties.State,
			}
			if pAPIs, err := listAllARM(ctx, client, base, withAPIVersion(prefix+"/products/"+url.PathEscape(it.Name)+"/apis", apiVer)); err == nil {
				for _, ar := range pAPIs {
					var a struct {
						Name string `json:"name"`
					}
					if json.Unmarshal(ar, &a) == nil && a.Name != "" {
						p.APIs = append(p.APIs, stripRevSuffix(a.Name))
					}
				}
			}
			if pol, err := getARMPolicy(ctx, client, prefix+"/products/"+url.PathEscape(it.Name), apiVer, "product", it.Name, workspace); err != nil {
				return err
			} else {
				p.Policy = pol
			}
			inv.Products = append(inv.Products, p)
		}
	}

	// Gateways (top-level or workspace)
	if items, err := listAllARM(ctx, client, base, withAPIVersion(prefix+"/gateways", apiVer)); err == nil {
		for _, raw := range items {
			var it struct {
				Name       string `json:"name"`
				Properties struct {
					Description string `json:"description"`
				} `json:"properties"`
			}
			if json.Unmarshal(raw, &it) != nil || SafeID(it.Name) != nil {
				continue
			}
			gw := model.Gateway{ID: it.Name, Description: it.Properties.Description}
			if gAPIs, err := listAllARM(ctx, client, base, withAPIVersion(prefix+"/gateways/"+url.PathEscape(it.Name)+"/apis", apiVer)); err == nil {
				for _, ar := range gAPIs {
					var a struct {
						Name string `json:"name"`
					}
					if json.Unmarshal(ar, &a) == nil && a.Name != "" {
						gw.APIs = append(gw.APIs, stripRevSuffix(a.Name))
					}
				}
			}
			inv.Gateways = append(inv.Gateways, gw)
		}
	}

	// Subscriptions (metadata only; never call :listSecrets)
	if items, err := listAllARM(ctx, client, base, withAPIVersion(prefix+"/subscriptions", apiVer)); err == nil {
		for _, raw := range items {
			var it struct {
				Name       string `json:"name"`
				Properties struct {
					Scope          string `json:"scope"`
					State          string `json:"state"`
					OwnerID        string `json:"ownerId"`
					AllowTracing   bool   `json:"allowTracing"`
					ExpirationDate string `json:"expirationDate"`
				} `json:"properties"`
			}
			if json.Unmarshal(raw, &it) != nil || SafeID(it.Name) != nil {
				continue
			}
			ownerRef := ""
			if it.Properties.OwnerID != "" {
				ownerRef = "owner-" + sha256Hex(it.Properties.OwnerID)[:12]
			}
			inv.Subscriptions = append(inv.Subscriptions, model.Subscription{
				ID:             it.Name,
				Workspace:      workspace,
				Scope:          it.Properties.Scope,
				State:          fallback(it.Properties.State, "active"),
				OwnerRef:       ownerRef,
				IsMaster:       strings.EqualFold(it.Name, "master"),
				AllowTracing:   it.Properties.AllowTracing,
				ExpirationDate: it.Properties.ExpirationDate,
			})
		}
	}

	// APIs
	apiItems, err := listAllARM(ctx, client, base, withAPIVersion(prefix+"/apis?expandApiVersionSet=true", apiVer))
	if err != nil {
		return fmt.Errorf("list apis: %w", err)
	}
	for _, raw := range apiItems {
		var it struct {
			Name       string `json:"name"`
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
			} `json:"properties"`
		}
		if json.Unmarshal(raw, &it) != nil {
			continue
		}
		if err := SafeID(it.Name); err != nil {
			return fmt.Errorf("api %q: %w", it.Name, err)
		}
		isCurrent := true
		if it.Properties.IsCurrent != nil {
			isCurrent = *it.Properties.IsCurrent
		}
		if !isCurrent {
			continue
		}
		subReq := true
		if it.Properties.SubscriptionRequired != nil {
			subReq = *it.Properties.SubscriptionRequired
		}
		apiType := strings.ToLower(fallback(it.Properties.APIType, fallback(it.Properties.Type, "http")))
		baseID := stripRevSuffix(it.Name)
		api := model.API{
			ID:                   baseID,
			Workspace:            workspace,
			DisplayName:          fallback(it.Properties.DisplayName, baseID),
			Description:          it.Properties.Description,
			Path:                 it.Properties.Path,
			ServiceURL:           it.Properties.ServiceURL,
			Type:                 apiType,
			Protocols:            it.Properties.Protocols,
			Revision:             fallback(it.Properties.APIRevision, "1"),
			IsCurrent:            true,
			APIVersion:           it.Properties.APIVersion,
			APIVersionSetID:      it.Properties.APIVersionSetID,
			SubscriptionRequired: subReq,
			Gateways:             []string{"managed"},
			ResourceURI:          fmt.Sprintf("subscriptions/%s/resourceGroups/%s/service/%s/apis/%s", cfg.SubscriptionID, cfg.ResourceGroup, cfg.ServiceName, baseID),
		}
		if it.Properties.SubscriptionKeyParamNames != nil {
			api.SubscriptionKeyHeaderName = it.Properties.SubscriptionKeyParamNames.Header
			api.SubscriptionKeyQueryName = it.Properties.SubscriptionKeyParamNames.Query
		}
		if it.Properties.APIVersionSet != nil {
			api.VersioningScheme = it.Properties.APIVersionSet.VersioningScheme
		}
		apiURL := prefix + "/apis/" + url.PathEscape(it.Name)
		if pol, err := getARMPolicy(ctx, client, apiURL, apiVer, "api", baseID, workspace); err != nil {
			return err
		} else {
			api.Policy = pol
		}
		if spec, err := exportARMSpec(ctx, client, apiURL, apiVer, apiType, cfg.OutDir, scopedID(workspace, baseID)); err != nil {
			inv.Warnings = append(inv.Warnings, model.Warning{
				Code:      "SPEC-EXPORT-WARN",
				Severity:  "WARN",
				Subject:   "api:" + baseID,
				Message:   fmt.Sprintf("Spec export skipped for %s: %v", baseID, err),
				DocAnchor: "docs/reference/edge-cases.md#spec-export",
			})
		} else {
			api.Spec = spec
		}
		if opItems, err := listAllARM(ctx, client, base, withAPIVersion(apiURL+"/operations", apiVer)); err == nil {
			for _, or := range opItems {
				var o struct {
					Name       string `json:"name"`
					Properties struct {
						DisplayName string `json:"displayName"`
						Method      string `json:"method"`
						URLTemplate string `json:"urlTemplate"`
					} `json:"properties"`
				}
				if json.Unmarshal(or, &o) != nil || SafeID(o.Name) != nil {
					continue
				}
				op := model.Operation{
					ID:          o.Name,
					DisplayName: o.Properties.DisplayName,
					Method:      o.Properties.Method,
					URLTemplate: o.Properties.URLTemplate,
				}
				if pol, err := getARMPolicy(ctx, client, apiURL+"/operations/"+url.PathEscape(o.Name), apiVer, "operation", o.Name, workspace); err != nil {
					return err
				} else {
					op.Policy = pol
				}
				api.Operations = append(api.Operations, op)
			}
		}
		api.SourceSHA256 = computeAPISourceHash(&api)
		inv.APIs = append(inv.APIs, api)
	}
	return nil
}

func getARMPolicy(ctx context.Context, client *rest.Client, prefix, apiVer, scope, id, workspace string) (*model.PolicyDoc, error) {
	u := withAPIVersion(prefix+"/policies/policy?format=xml", apiVer)
	var resp struct {
		Properties struct {
			Value string `json:"value"`
		} `json:"properties"`
	}
	if err := client.DoJSON(ctx, "GET", u, nil, &resp); err != nil {
		if rest.IsNotFound(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("get policy %s: %w", scope+":"+id, err)
	}
	if strings.TrimSpace(resp.Properties.Value) == "" {
		return nil, nil
	}
	norm, err := NormalizePolicyXML(resp.Properties.Value)
	if err != nil {
		return nil, fmt.Errorf("normalize policy %s: %w", scope+":"+id, err)
	}
	return &model.PolicyDoc{
		ID:        id,
		Scope:     scope,
		Workspace: workspace,
		XML:       norm,
		SHA256:    sha256Hex(norm),
	}, nil
}

func exportARMSpec(ctx context.Context, client *rest.Client, apiURL, apiVer, apiType, outDir, safeKey string) (*model.SpecRef, error) {
	var formatParam, specFormat, mediaType, ext string
	switch apiType {
	case "http", "":
		formatParam, specFormat, mediaType, ext = "openapi+json-link", "openapi", "application/json", ".json"
	case "soap":
		formatParam, specFormat, mediaType, ext = "wsdl-link", "wsdl", "application/wsdl+xml", ".wsdl"
	default:
		return nil, nil
	}
	u := withAPIVersion(apiURL+"?export=true&format="+url.QueryEscape(formatParam), apiVer)
	raw, err := client.DoRaw(ctx, "GET", u, true)
	if err != nil {
		if rest.IsNotFound(err) {
			return nil, nil
		}
		return nil, err
	}
	link := parseExportLink(raw)
	if link == "" {
		return nil, nil
	}
	data, err := client.DoRaw(ctx, "GET", link, false)
	if err != nil {
		return nil, err
	}
	if specFormat == "openapi" {
		if stripped, err := StripOpenAPIExamples(data); err == nil {
			data = stripped
		}
	}
	rel := filepath.ToSlash(filepath.Join("specs", safeKey+ext))
	if err := os.WriteFile(filepath.Join(outDir, rel), data, 0o644); err != nil {
		return nil, err
	}
	return &model.SpecRef{
		Format:      specFormat,
		MediaType:   mediaType,
		Relative:    rel,
		SizeBytes:   int64(len(data)),
		IsYAML:      false,
		IsOpenAPI31: detectOpenAPI31(data),
		SHA256:      sha256Hex(string(data)),
	}, nil
}

// parseExportLink supports all three ARM export JSON envelope variants:
// {"value":{"link":"..."}}, {"properties":{"value":{"link":"..."}}}, and {"link":"..."}.
func parseExportLink(raw []byte) string {
	var env struct {
		Link  string `json:"link"`
		Value *struct {
			Link string `json:"link"`
		} `json:"value"`
		Properties *struct {
			Link  string `json:"link"`
			Value *struct {
				Link string `json:"link"`
			} `json:"value"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return ""
	}
	if env.Value != nil && env.Value.Link != "" {
		return env.Value.Link
	}
	if env.Properties != nil {
		if env.Properties.Value != nil && env.Properties.Value.Link != "" {
			return env.Properties.Value.Link
		}
		if env.Properties.Link != "" {
			return env.Properties.Link
		}
	}
	return env.Link
}

func listAllARM(ctx context.Context, client *rest.Client, base, firstURL string) ([]json.RawMessage, error) {
	var all []json.RawMessage
	next := firstURL
	for page := 0; next != "" && page < 1000; page++ {
		var p armPage
		if err := client.DoJSON(ctx, "GET", next, nil, &p); err != nil {
			return nil, err
		}
		all = append(all, p.Value...)
		if p.NextLink != "" && !rest.SameOrigin(base, p.NextLink) {
			return nil, fmt.Errorf("refusing cross-origin nextLink %s", rest.RedactURL(p.NextLink))
		}
		next = p.NextLink
	}
	return all, nil
}

func withAPIVersion(u, apiVer string) string {
	if strings.Contains(u, "?") {
		return u + "&api-version=" + url.QueryEscape(apiVer)
	}
	return u + "?api-version=" + url.QueryEscape(apiVer)
}
