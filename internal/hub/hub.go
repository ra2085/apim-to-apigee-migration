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

// Package hub registers extracted Azure APIM inventories in Apigee API hub
// using a custom USER_OWNED plugin and POST :collectApiData (Path B).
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
	// DefaultActionID is the action configured on the custom plugin.
	DefaultActionID = "sync-metadata"
	// MaxRawSpecBytes leaves headroom for ~33% base64 expansion against API hub's 10 MB spec/message limit.
	MaxRawSpecBytes = 7 * 1024 * 1024
)

// SyncConfig controls API hub registration.
type SyncConfig struct {
	Endpoint         string
	Project          string
	Location         string
	PluginID         string
	PluginInstanceID string
	InventoryDir     string
	DryRun           bool
}

// SyncResult summarizes a hub sync run.
type SyncResult struct {
	PluginName         string   `json:"pluginName"`
	PluginInstanceName string   `json:"pluginInstanceName"`
	APIsSynced         int      `json:"apisSynced"`
	SpecsSkipped       int      `json:"specsSkipped"`
	DryRun             bool     `json:"dryRun"`
	Warnings           []string `json:"warnings,omitempty"`
}

type operation struct {
	Name  string `json:"name"`
	Done  bool   `json:"done"`
	Error *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error,omitempty"`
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

// Sync ensures the custom USER_OWNED plugin, instance, and API-scoped migration
// attributes exist, then pushes 1 APIMetadata per :collectApiData call.
func Sync(ctx context.Context, client *rest.Client, cfg SyncConfig, inv *model.Inventory, assessment *model.AssessmentReport) (*SyncResult, error) {
	base, err := rest.NormalizeBaseURL(cfg.Endpoint)
	if err != nil {
		return nil, err
	}
	if cfg.Project == "" || cfg.Location == "" {
		return nil, fmt.Errorf("both project and location are required for API hub sync")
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

	parent := fmt.Sprintf("projects/%s/locations/%s", cfg.Project, cfg.Location)
	pluginName := fmt.Sprintf("%s/plugins/%s", parent, pluginID)
	instName := fmt.Sprintf("%s/instances/%s", pluginName, instID)

	res := &SyncResult{
		PluginName:         pluginName,
		PluginInstanceName: instName,
		DryRun:             cfg.DryRun,
	}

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

	assessByID := map[string]model.APIAssessment{}
	if assessment != nil {
		for _, a := range assessment.APIs {
			assessByID[a.Workspace+"\x00"+a.ID] = a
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
	attrs := map[string]any{
		parent + "/attributes/migration-source-id": stringAttr(api.ResourceURI),
		parent + "/attributes/migration-status":    stringAttr("discovered"),
		parent + "/attributes/source-gateway":      stringAttr("azure-apim"),
	}
	if hasAssess {
		attrs[parent+"/attributes/migration-wave"] = stringAttr(fmt.Sprintf("wave-%d", aa.Wave))
		attrs[parent+"/attributes/migration-tier"] = stringAttr(fmt.Sprintf("tier-%d-%s", aa.Tier, strings.ToLower(aa.TierLabel)))
	}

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
