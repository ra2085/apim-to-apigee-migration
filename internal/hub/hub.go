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

// Package hub registers extracted Azure APIM inventories in Apigee API hub.
// Path B creates a custom USER_OWNED plugin and pushes APIs via POST :collectApiData.
// Path A detection checks for an existing system-azure-apim plugin instance matching
// the same Azure APIM service and falls back to --enrich-only (PATCHing API-scoped
// migration-* custom attributes only).
package hub

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ra2085/apim-to-apigee-migration/internal/model"
	"github.com/ra2085/apim-to-apigee-migration/internal/rest"
)

const (
	// DefaultPluginID is the custom USER_OWNED plugin identifier (must not start with "system").
	DefaultPluginID = "apim2apigee"
	// SystemAzureAPIMPluginID is the built-in API hub plugin for Azure APIM (Path A).
	SystemAzureAPIMPluginID = "system-azure-apim"
	// DefaultActionID is the action configured on the custom plugin.
	DefaultActionID = "sync-metadata"
	// MaxRawSpecBytes leaves headroom for ~33% base64 expansion against API hub's 10 MB spec/message limit.
	MaxRawSpecBytes = 7 * 1024 * 1024
)

// SyncConfig controls API hub registration.
type SyncConfig struct {
	Endpoint               string
	Project                string
	Location               string
	PluginID               string
	PluginInstanceID       string
	InventoryDir           string
	TenantID               string // Optional Azure Entra tenant ID for Path A instance matching.
	EnrichOnly             bool   // Only PATCH API-scoped migration-* attributes on existing APIs.
	DisableSystemDetection bool   // Skip ListPluginInstances check for system-azure-apim.
	DryRun                 bool
}

// SyncResult summarizes a hub sync run.
type SyncResult struct {
	Mode                   string   `json:"mode"` // "collect" (Path B) or "enrich-only" (Path A)
	PluginName             string   `json:"pluginName,omitempty"`
	PluginInstanceName     string   `json:"pluginInstanceName,omitempty"`
	DetectedSystemInstance string   `json:"detectedSystemInstance,omitempty"`
	APIsSynced             int      `json:"apisSynced"`
	APIsEnriched           int      `json:"apisEnriched"`
	APIsUnmatched          int      `json:"apisUnmatched,omitempty"`
	SpecsSkipped           int      `json:"specsSkipped"`
	DryRun                 bool     `json:"dryRun"`
	Warnings               []string `json:"warnings,omitempty"`
}

type operation struct {
	Name  string `json:"name"`
	Done  bool   `json:"done"`
	Error *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

type configVariable struct {
	StringValue string `json:"stringValue,omitempty"`
}

type pluginInstance struct {
	Name             string                    `json:"name"`
	DisplayName      string                    `json:"displayName,omitempty"`
	State            string                    `json:"state,omitempty"`
	AdditionalConfig map[string]configVariable `json:"additionalConfig,omitempty"`
}

type apiResource struct {
	Name        string         `json:"name"`
	DisplayName string         `json:"displayName"`
	Attributes  map[string]any `json:"attributes,omitempty"`
}

var migrationAttributes = []struct {
	id          string
	displayName string
	description string
}{
	{"migration-source-id", "Migration Source ID", "Original API identifier from the source gateway."},
	{"migration-wave", "Migration Wave", "Assigned migration wave."},
	{"migration-status", "Migration Status", "Current migration lifecycle status."},
	{"migration-tier", "Migration Tier", "Complexity tier assigned during assessment."},
	{"source-gateway", "Source Gateway", "Source API gateway platform."},
}

// Sync registers or enriches an extracted Azure APIM inventory in API hub.
// When an existing system-azure-apim plugin instance matches the same Azure
// service (and detection is enabled), Sync automatically switches to enrich-only
// mode so it does not create duplicate catalog entries or write to the built-in
// plugin.
func Sync(ctx context.Context, client *rest.Client, cfg SyncConfig, inv *model.Inventory, assessment *model.AssessmentReport) (*SyncResult, error) {
	base, err := rest.NormalizeBaseURL(cfg.Endpoint)
	if err != nil {
		return nil, err
	}
	if cfg.Project == "" || cfg.Location == "" {
		return nil, fmt.Errorf("both project and location are required for API hub sync")
	}

	parent := fmt.Sprintf("projects/%s/locations/%s", cfg.Project, cfg.Location)
	res := &SyncResult{
		Mode:   "collect",
		DryRun: cfg.DryRun,
	}

	assessByID := map[string]model.APIAssessment{}
	if assessment != nil {
		for _, a := range assessment.APIs {
			assessByID[a.Workspace+"\x00"+a.ID] = a
		}
	}

	enrichOnly := cfg.EnrichOnly
	if !enrichOnly && !cfg.DisableSystemDetection && client != nil && !cfg.DryRun &&
		inv.Source.SubscriptionID != "" && inv.Source.ResourceGroup != "" && inv.Source.ServiceName != "" {
		matched, warn := detectSystemAzureAPIMInstance(ctx, client, base, parent, cfg.TenantID, inv.Source)
		if warn != "" {
			res.Warnings = append(res.Warnings, warn)
		}
		if matched != "" {
			enrichOnly = true
			res.DetectedSystemInstance = matched
			res.Warnings = append(res.Warnings, fmt.Sprintf("Detected existing %s plugin instance %s matching service %q; switching to --enrich-only mode (PATCHing API-scoped migration-* attributes only).", SystemAzureAPIMPluginID, matched, inv.Source.ServiceName))
		}
	}

	if enrichOnly {
		res.Mode = "enrich-only"
		res.PluginName = fmt.Sprintf("%s/plugins/%s", parent, SystemAzureAPIMPluginID)
		res.PluginInstanceName = res.DetectedSystemInstance
		if err := enrichExistingAPIs(ctx, client, base, parent, cfg.DryRun, inv, assessByID, res); err != nil {
			return nil, err
		}
		return res, nil
	}

	pluginID := cfg.PluginID
	if pluginID == "" {
		pluginID = DefaultPluginID
	}
	if strings.HasPrefix(strings.ToLower(pluginID), "system") {
		return nil, fmt.Errorf("custom API hub plugin ID %q must not start with 'system'", pluginID)
	}
	instID := cfg.PluginInstanceID
	if instID == "" {
		instID = sanitizeID("apim-" + inv.Service.Name)
	}

	pluginName := fmt.Sprintf("%s/plugins/%s", parent, pluginID)
	instName := fmt.Sprintf("%s/instances/%s", pluginName, instID)
	res.PluginName = pluginName
	res.PluginInstanceName = instName

	if !cfg.DryRun {
		if err := ensurePlugin(ctx, client, base, parent, pluginID, pluginName); err != nil {
			return nil, err
		}
		if err := ensurePluginInstance(ctx, client, base, pluginName, instID, instName, inv.Service.Name); err != nil {
			return nil, err
		}
		if err := ensureAttributes(ctx, client, base, parent); err != nil {
			return nil, err
		}
	}

	now := time.Now().UTC().Format(time.RFC3339)
	collectURL := fmt.Sprintf("%s/v1/%s:collectApiData", base, parent)

	for _, api := range inv.APIs {
		aa, hasAssess := assessByID[api.Workspace+"\x00"+api.ID]
		payload, skippedSpec, warn := buildCollectPayload(parent, instName, now, cfg.InventoryDir, inv, api, aa, hasAssess)
		if skippedSpec {
			res.SpecsSkipped++
		}
		if warn != "" {
			res.Warnings = append(res.Warnings, warn)
		}
		if !cfg.DryRun {
			var op operation
			if err := client.DoJSON(ctx, "POST", collectURL, payload, &op); err != nil {
				return nil, fmt.Errorf("collectApiData for %s: %w", api.ID, err)
			}
			// :collectApiData can return HTTP 200 with done=true and an embedded Operation.error.
			if op.Error != nil {
				return nil, fmt.Errorf("collectApiData rejected %s (code %d): %s", api.ID, op.Error.Code, op.Error.Message)
			}
			if !op.Done && op.Name != "" {
				if err := pollOperation(ctx, client, base, op.Name); err != nil {
					return nil, fmt.Errorf("collectApiData operation for %s: %w", api.ID, err)
				}
			}
		}
		res.APIsSynced++
	}
	return res, nil
}

func detectSystemAzureAPIMInstance(ctx context.Context, client *rest.Client, base, parent, tenantID string, src model.SourceInfo) (string, string) {
	pageToken := ""
	for page := 0; page < 100; page++ {
		u := fmt.Sprintf("%s/v1/%s/plugins/%s/instances?pageSize=100", base, parent, SystemAzureAPIMPluginID)
		if pageToken != "" {
			u += "&pageToken=" + url.QueryEscape(pageToken)
		}
		var resp struct {
			PluginInstances []pluginInstance `json:"pluginInstances"`
			NextPageToken   string           `json:"nextPageToken"`
		}
		if err := client.DoJSON(ctx, "GET", u, nil, &resp); err != nil {
			if rest.IsNotFound(err) {
				return "", ""
			}
			if rest.IsForbidden(err) {
				return "", fmt.Sprintf("Could not list %s plugin instances (HTTP 403); continuing with Path B (pass --enrich-only if a built-in Azure APIM plugin is already managing this service).", SystemAzureAPIMPluginID)
			}
			return "", fmt.Sprintf("Could not check existing %s plugin instances (%v); continuing with Path B.", SystemAzureAPIMPluginID, err)
		}
		for _, inst := range resp.PluginInstances {
			if matchesAzureService(inst.AdditionalConfig, tenantID, src) {
				return inst.Name, ""
			}
		}
		if resp.NextPageToken == "" {
			break
		}
		pageToken = resp.NextPageToken
	}
	return "", ""
}

func matchesAzureService(cfg map[string]configVariable, tenantID string, src model.SourceInfo) bool {
	if len(cfg) == 0 {
		return false
	}
	lookup := func(keys ...string) string {
		for _, want := range keys {
			normWant := normalizeConfigKey(want)
			for k, v := range cfg {
				if normalizeConfigKey(k) == normWant && strings.TrimSpace(v.StringValue) != "" {
					return strings.TrimSpace(v.StringValue)
				}
			}
		}
		return ""
	}
	sub := lookup("subscriptionId", "subscription_id", "azureSubscriptionId")
	rg := lookup("resourceGroup", "resource_group", "resourceGroupName", "resource_group_name")
	svc := lookup("serviceName", "service_name", "apimServiceName", "instanceName")
	if !strings.EqualFold(sub, src.SubscriptionID) ||
		!strings.EqualFold(rg, src.ResourceGroup) ||
		!strings.EqualFold(svc, src.ServiceName) {
		return false
	}
	if strings.TrimSpace(tenantID) != "" {
		instTenant := lookup("tenantId", "tenant_id", "azureTenantId")
		if instTenant != "" && !strings.EqualFold(instTenant, strings.TrimSpace(tenantID)) {
			return false
		}
	}
	return true
}

func normalizeConfigKey(k string) string {
	r := strings.NewReplacer("_", "", "-", "", " ", "")
	return strings.ToLower(r.Replace(k))
}

func enrichExistingAPIs(ctx context.Context, client *rest.Client, base, parent string, dryRun bool, inv *model.Inventory, assessByID map[string]model.APIAssessment, res *SyncResult) error {
	if dryRun || client == nil {
		res.APIsEnriched = len(inv.APIs)
		res.Warnings = append(res.Warnings, "Dry-run in --enrich-only mode: skipped listing and PATCHing live API hub resources.")
		return nil
	}
	if err := ensureAttributes(ctx, client, base, parent); err != nil {
		return err
	}
	existing, err := listAPIs(ctx, client, base, parent)
	if err != nil {
		return fmt.Errorf("list APIs for enrichment: %w", err)
	}

	sourceAttrKey := parent + "/attributes/migration-source-id"
	bySourceID := map[string][]apiResource{}
	byDisplayName := map[string][]apiResource{}
	for _, a := range existing {
		if sid := extractFirstStringAttr(a.Attributes, sourceAttrKey); sid != "" {
			bySourceID[strings.ToLower(sid)] = append(bySourceID[strings.ToLower(sid)], a)
		}
		if dn := strings.ToLower(strings.TrimSpace(a.DisplayName)); dn != "" {
			byDisplayName[dn] = append(byDisplayName[dn], a)
		}
	}

	for _, api := range inv.APIs {
		var matches []apiResource
		if api.ResourceURI != "" {
			matches = bySourceID[strings.ToLower(api.ResourceURI)]
		}
		if len(matches) == 0 {
			matches = byDisplayName[strings.ToLower(strings.TrimSpace(api.DisplayName))]
		}
		if len(matches) == 0 {
			res.APIsUnmatched++
			res.Warnings = append(res.Warnings, fmt.Sprintf("enrich-only: no existing API hub entry matched %q (id=%s); skipped.", api.DisplayName, api.ID))
			continue
		}
		if len(matches) > 1 {
			res.APIsUnmatched++
			res.Warnings = append(res.Warnings, fmt.Sprintf("enrich-only: %d existing API hub entries matched %q (id=%s); skipped to avoid ambiguous update.", len(matches), api.DisplayName, api.ID))
			continue
		}

		target := matches[0]
		merged := map[string]any{}
		for k, v := range target.Attributes {
			merged[k] = v
		}
		aa, hasAssess := assessByID[api.Workspace+"\x00"+api.ID]
		for k, v := range buildMigrationAttributes(parent, api, aa, hasAssess) {
			merged[k] = v
		}
		body := map[string]any{
			"name":       target.Name,
			"attributes": merged,
		}
		u := fmt.Sprintf("%s/v1/%s?updateMask=attributes", base, strings.TrimLeft(target.Name, "/"))
		if err := client.DoJSON(ctx, "PATCH", u, body, nil); err != nil {
			return fmt.Errorf("patch API %s attributes: %w", target.Name, err)
		}
		res.APIsEnriched++
	}
	return nil
}

func listAPIs(ctx context.Context, client *rest.Client, base, parent string) ([]apiResource, error) {
	var all []apiResource
	pageToken := ""
	for page := 0; page < 200; page++ {
		u := fmt.Sprintf("%s/v1/%s/apis?pageSize=100", base, parent)
		if pageToken != "" {
			u += "&pageToken=" + url.QueryEscape(pageToken)
		}
		var resp struct {
			APIs          []apiResource `json:"apis"`
			NextPageToken string        `json:"nextPageToken"`
		}
		if err := client.DoJSON(ctx, "GET", u, nil, &resp); err != nil {
			return nil, err
		}
		all = append(all, resp.APIs...)
		if resp.NextPageToken == "" {
			break
		}
		pageToken = resp.NextPageToken
	}
	return all, nil
}

func extractFirstStringAttr(attrs map[string]any, key string) string {
	raw, ok := attrs[key]
	if !ok || raw == nil {
		return ""
	}
	m, ok := raw.(map[string]any)
	if !ok {
		return ""
	}
	sv, ok := m["stringValues"].(map[string]any)
	if !ok {
		return ""
	}
	vals, ok := sv["values"].([]any)
	if !ok || len(vals) == 0 {
		return ""
	}
	s, _ := vals[0].(string)
	return strings.TrimSpace(s)
}

func buildMigrationAttributes(parent string, api model.API, aa model.APIAssessment, hasAssess bool) map[string]any {
	attrs := map[string]any{
		parent + "/attributes/migration-source-id": stringAttr(api.ResourceURI),
		parent + "/attributes/migration-status":    stringAttr("discovered"),
		parent + "/attributes/source-gateway":      stringAttr("azure-apim"),
	}
	if hasAssess {
		attrs[parent+"/attributes/migration-wave"] = stringAttr(fmt.Sprintf("wave-%d", aa.Wave))
		attrs[parent+"/attributes/migration-tier"] = stringAttr(fmt.Sprintf("tier-%d-%s", aa.Tier, strings.ToLower(aa.TierLabel)))
	}
	return attrs
}

func ensurePlugin(ctx context.Context, client *rest.Client, base, parent, pluginID, pluginName string) error {
	var existing map[string]any
	err := client.DoJSON(ctx, "GET", fmt.Sprintf("%s/v1/%s", base, pluginName), nil, &existing)
	if err == nil {
		return nil
	}
	if !rest.IsNotFound(err) {
		return fmt.Errorf("get plugin %s: %w", pluginID, err)
	}
	// Omit hostingService, configTemplate, and legacy type fields.
	body := map[string]any{
		"displayName":    "Azure APIM Migration Sync (apim2apigee)",
		"description":    "Custom USER_OWNED plugin for registering Azure APIM inventories into API hub.",
		"pluginCategory": "API_GATEWAY",
		"gatewayType":    "AZURE_API_MANAGEMENT",
		"actionsConfig": []map[string]any{
			{
				"id":          DefaultActionID,
				"displayName": "Sync Metadata",
				"description": "Upsert API metadata pushed via apim2apigee hub sync.",
				"triggerMode": "NON_API_HUB_MANAGED",
			},
		},
	}
	u := fmt.Sprintf("%s/v1/%s/plugins?pluginId=%s", base, parent, url.QueryEscape(pluginID))
	if err := client.DoJSON(ctx, "POST", u, body, nil); err != nil {
		return fmt.Errorf("create plugin %s: %w", pluginID, err)
	}
	return nil
}

func ensurePluginInstance(ctx context.Context, client *rest.Client, base, pluginName, instID, instName, serviceName string) error {
	var existing map[string]any
	err := client.DoJSON(ctx, "GET", fmt.Sprintf("%s/v1/%s", base, instName), nil, &existing)
	if err == nil {
		return nil
	}
	if !rest.IsNotFound(err) {
		return fmt.Errorf("get plugin instance %s: %w", instID, err)
	}
	// Do NOT call :enableAction; without hostingService the action starts ENABLED.
	body := map[string]any{
		"displayName": "Azure APIM - " + serviceName,
		"actions": []map[string]any{
			{
				"actionId": DefaultActionID,
				"curationConfig": map[string]any{
					"curationType": "DEFAULT_CURATION_FOR_API_METADATA",
				},
			},
		},
	}
	u := fmt.Sprintf("%s/v1/%s/instances?pluginInstanceId=%s", base, pluginName, url.QueryEscape(instID))
	var op operation
	if err := client.DoJSON(ctx, "POST", u, body, &op); err != nil {
		return fmt.Errorf("create plugin instance %s: %w", instID, err)
	}
	if op.Error != nil {
		return fmt.Errorf("create plugin instance %s failed (code %d): %s", instID, op.Error.Code, op.Error.Message)
	}
	if !op.Done && op.Name != "" {
		return pollOperation(ctx, client, base, op.Name)
	}
	return nil
}

func ensureAttributes(ctx context.Context, client *rest.Client, base, parent string) error {
	for _, attr := range migrationAttributes {
		name := fmt.Sprintf("%s/attributes/%s", parent, attr.id)
		var existing map[string]any
		err := client.DoJSON(ctx, "GET", fmt.Sprintf("%s/v1/%s", base, name), nil, &existing)
		if err == nil {
			continue
		}
		if !rest.IsNotFound(err) {
			return fmt.Errorf("get attribute %s: %w", attr.id, err)
		}
		body := map[string]any{
			"displayName": attr.displayName,
			"description": attr.description,
			"scope":       "API",
			"dataType":    "STRING",
			"cardinality": 1,
		}
		u := fmt.Sprintf("%s/v1/%s/attributes?attributeId=%s", base, parent, url.QueryEscape(attr.id))
		if err := client.DoJSON(ctx, "POST", u, body, nil); err != nil {
			return fmt.Errorf("create attribute %s: %w", attr.id, err)
		}
	}
	return nil
}

func buildCollectPayload(parent, instName, ts, invDir string, inv *model.Inventory, api model.API, aa model.APIAssessment, hasAssess bool) (map[string]any, bool, string) {
	// Leave api.fingerprint empty so API hub derives it consistently from displayName.
	attrs := buildMigrationAttributes(parent, api, aa, hasAssess)

	versionDisplay := strings.TrimSpace(api.APIVersion)
	if versionDisplay == "" {
		versionDisplay = "1"
	}

	gwHost := strings.TrimRight(inv.Service.GatewayURL, "/")
	if gwHost == "" {
		gwHost = "https://" + inv.Service.Name + ".azure-api.net"
	}
	endpoint := gwHost + "/" + strings.TrimLeft(api.Path, "/")
	if api.Type == "websocket" {
		endpoint = strings.Replace(endpoint, "https://", "wss://", 1)
	}

	deployment := map[string]any{
		"deployment": map[string]any{
			"displayName":    inv.Service.Name,
			"deploymentType": enumAttr("azure-apim"),
			"resourceUri":    api.ResourceURI,
			"endpoints":      []string{endpoint},
			"sourceRevision": api.Revision,
		},
		"originalId":         api.ResourceURI,
		"originalUpdateTime": ts,
	}

	var specs []map[string]any
	skippedSpec := false
	warn := ""
	if api.Spec != nil && invDir != "" {
		specPath := filepath.Join(invDir, filepath.FromSlash(api.Spec.Relative))
		data, err := os.ReadFile(specPath)
		if err != nil {
			skippedSpec = true
			warn = fmt.Sprintf("api %s: could not read spec %s: %v", api.ID, api.Spec.Relative, err)
		} else if len(data) > MaxRawSpecBytes {
			skippedSpec = true
			warn = fmt.Sprintf("api %s: spec is %d bytes (>7 MiB raw cap before base64 expansion); registering metadata only", api.ID, len(data))
		} else if specType := mapSpecType(api.Spec.Format); specType != "" {
			specs = append(specs, map[string]any{
				"spec": map[string]any{
					"displayName": api.DisplayName + " Spec",
					"specType":    enumAttr(specType),
					"contents": map[string]any{
						"mimeType": api.Spec.MediaType,
						"contents": base64.StdEncoding.EncodeToString(data),
					},
				},
				"originalId":             api.ResourceURI + "/spec",
				"originalUpdateTime":     ts,
				"deploymentResourceUris": []string{api.ResourceURI},
			})
		}
	}

	versionMeta := map[string]any{
		"version": map[string]any{
			"displayName": versionDisplay,
		},
		"originalId":         api.ResourceURI + "/versions/" + versionDisplay,
		"originalUpdateTime": ts,
		"deployments":        []map[string]any{deployment},
	}
	if len(specs) > 0 {
		versionMeta["specs"] = specs
	}

	apiObj := map[string]any{
		"displayName": api.DisplayName,
		"attributes":  attrs,
	}
	if api.Description != "" {
		apiObj["description"] = api.Description
	}
	if style := mapAPIStyle(api.Type); style != "" {
		apiObj["apiStyle"] = enumAttr(style)
	}

	payload := map[string]any{
		"collectionType": "COLLECTION_TYPE_UPSERT",
		"pluginInstance": instName,
		"actionId":       DefaultActionID,
		"apiData": map[string]any{
			"apiMetadataList": map[string]any{
				"apiMetadata": []map[string]any{
					{
						"api":                apiObj,
						"versions":           []map[string]any{versionMeta},
						"originalId":         api.ResourceURI,
						"originalUpdateTime": ts,
					},
				},
			},
		},
	}
	return payload, skippedSpec, warn
}

func pollOperation(ctx context.Context, client *rest.Client, base, opName string) error {
	u := fmt.Sprintf("%s/v1/%s", base, strings.TrimLeft(opName, "/"))
	for i := 0; i < 60; i++ {
		var op operation
		if err := client.DoJSON(ctx, "GET", u, nil, &op); err != nil {
			return err
		}
		if op.Error != nil {
			return fmt.Errorf("operation error (code %d): %s", op.Error.Code, op.Error.Message)
		}
		if op.Done {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
	return fmt.Errorf("timed out waiting for operation %s", opName)
}

func stringAttr(val string) map[string]any {
	return map[string]any{
		"stringValues": map[string]any{
			"values": []string{val},
		},
	}
}

func enumAttr(id string) map[string]any {
	return map[string]any{
		"enumValues": map[string]any{
			"values": []map[string]any{{"id": id}},
		},
	}
}

func mapSpecType(format string) string {
	switch strings.ToLower(format) {
	case "openapi":
		return "openapi"
	case "wsdl":
		return "wsdl"
	case "proto":
		return "proto"
	case "graphql":
		return "sdl"
	case "odata":
		return "edmx"
	default:
		return ""
	}
}

func mapAPIStyle(apiType string) string {
	switch strings.ToLower(apiType) {
	case "http", "":
		return "rest"
	case "soap", "graphql", "grpc", "websocket", "odata":
		return strings.ToLower(apiType)
	default:
		return "rest"
	}
}

func sanitizeID(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-")
	for len(out) < 4 {
		out += "x"
	}
	if len(out) > 48 {
		out = strings.TrimRight(out[:48], "-")
	}
	return out
}
