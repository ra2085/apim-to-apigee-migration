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

// Command apim2apigee is an experimental, dependency-free Go CLI for migrating
// Azure API Management (APIM) inventories into Apigee X and Apigee API hub.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/ra2085/apim-to-apigee-migration/internal/assess"
	"github.com/ra2085/apim-to-apigee-migration/internal/extract"
	"github.com/ra2085/apim-to-apigee-migration/internal/hub"
	"github.com/ra2085/apim-to-apigee-migration/internal/model"
	"github.com/ra2085/apim-to-apigee-migration/internal/rest"
	"github.com/ra2085/apim-to-apigee-migration/internal/scaffold"
	"github.com/ra2085/apim-to-apigee-migration/internal/validate"
)

const version = "0.1.0-experimental"

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		printUsage()
		return model.ExitOK
	}
	ctx := context.Background()
	switch args[0] {
	case "version":
		fmt.Println("apim2apigee", version)
		return model.ExitOK
	case "extract":
		return cmdExtract(ctx, args[1:])
	case "assess":
		return cmdAssess(args[1:])
	case "hub":
		return cmdHub(ctx, args[1:])
	case "scaffold":
		return cmdScaffold(args[1:])
	case "validate":
		return cmdValidate(ctx, args[1:])
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n", args[0])
		printUsage()
		return model.ExitUsage
	}
}

func printUsage() {
	fmt.Print(`apim2apigee - Experimental Azure APIM to Apigee X migration CLI (` + version + `)

4-Step Migration Workflow:
  1. Provision Apigee X + API hub (see examples/poc-quickstart/)
  2. Extract & catalog in API hub:
       apim2apigee extract --from-apiops fixtures/01-standard-rest --out out/inv
       apim2apigee hub sync --inventory out/inv/inventory.json --project HUB_PROJECT --location us-central1 --dry-run
  3. Assess & scaffold Native Apigee XML proxies:
       apim2apigee assess --inventory out/inv/inventory.json --out out/report
       apim2apigee scaffold --inventory out/inv/inventory.json --assessment out/report/assessment.json --out out/proxies
  4. Validate (offline or against Apigee X):
       apim2apigee validate --dir out/proxies --offline

Commands:
  extract   Read-only APIM extraction (ARM REST or offline apiops/apiops-cli folder)
  assess    Resolve policy inheritance, score Tier 1-4, check limits & metering
  hub       Manage Apigee API hub registration (subcommand: sync)
  scaffold  Generate Native Apigee XML bundles (apiproxy/ + sharedflowbundle/)
  validate  Run built-in XML/AST checks and optional server-side ?action=validate
  version   Print version

Run 'apim2apigee <command> -h' for flags. Pass --json for structured stdout output.
`)
}

func cmdExtract(ctx context.Context, args []string) int {
	fs := flag.NewFlagSet("extract", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	fromAPIOps := fs.String("from-apiops", "", "Path to offline Azure/apiops or Azure/apiops-cli export folder")
	subID := fs.String("subscription", "", "Azure subscription ID (live ARM mode)")
	rg := fs.String("resource-group", "", "Azure resource group (live ARM mode)")
	svc := fs.String("service", "", "Azure APIM service name")
	armEndpoint := fs.String("arm-endpoint", rest.DefaultARMEndpoint, "Azure ARM endpoint base URL")
	apiVer := fs.String("api-version", extract.DefaultARMVersion, "Azure APIM ARM api-version")
	outDir := fs.String("out", "out/inventory", "Output directory")
	asJSON := fs.Bool("json", false, "Emit JSON summary to stdout")
	if err := fs.Parse(args); err != nil {
		return model.ExitUsage
	}

	var inv *model.Inventory
	var err error
	if *fromAPIOps != "" {
		inv, _, err = extract.FromAPIOps(*fromAPIOps, *outDir, *svc)
	} else {
		if *subID == "" || *rg == "" || *svc == "" {
			fmt.Fprintln(os.Stderr, "error: provide --from-apiops OR (--subscription, --resource-group, --service)")
			return model.ExitUsage
		}
		client := rest.New(rest.AzTokenProvider{Resource: *armEndpoint})
		inv, _, err = extract.FromARM(ctx, client, extract.ARMConfig{
			Endpoint:       *armEndpoint,
			APIVersion:     *apiVer,
			SubscriptionID: *subID,
			ResourceGroup:  *rg,
			ServiceName:    *svc,
			OutDir:         *outDir,
		})
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "extract error: %v\n", err)
		return model.ExitRuntime
	}

	summary := map[string]any{
		"service":        inv.Service.Name,
		"source":         inv.Source.Kind,
		"apis":           len(inv.APIs),
		"workspaces":     len(inv.Workspaces),
		"products":       len(inv.Products),
		"fragments":      len(inv.PolicyFragments),
		"subscriptions":  len(inv.Subscriptions),
		"redactions":     inv.RedactionCount,
		"outDir":         *outDir,
		"offlineFixture": !inv.ValidatedAgainstLiveAPIM,
	}
	emit(*asJSON, summary, fmt.Sprintf("Extracted %d API(s), %d workspace(s), %d redaction(s) to %s",
		len(inv.APIs), len(inv.Workspaces), inv.RedactionCount, *outDir))
	return model.ExitOK
}

func cmdAssess(args []string) int {
	fs := flag.NewFlagSet("assess", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	invPath := fs.String("inventory", "", "Path to inventory.json")
	outDir := fs.String("out", "out/report", "Output directory")
	asJSON := fs.Bool("json", false, "Emit full assessment JSON to stdout")
	if err := fs.Parse(args); err != nil {
		return model.ExitUsage
	}
	if *invPath == "" {
		fmt.Fprintln(os.Stderr, "error: --inventory is required")
		return model.ExitUsage
	}
	inv, err := loadInventory(*invPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "load inventory: %v\n", err)
		return model.ExitRuntime
	}
	rep, err := assess.Run(inv)
	if err != nil {
		fmt.Fprintf(os.Stderr, "assess error: %v\n", err)
		return model.ExitRuntime
	}
	if err := assess.WriteOutputs(*outDir, rep); err != nil {
		fmt.Fprintf(os.Stderr, "write assessment: %v\n", err)
		return model.ExitRuntime
	}
	emit(*asJSON, rep, fmt.Sprintf("Assessed %d API(s): T1=%d T2=%d T3=%d T4=%d (%d warnings) -> %s/report.md",
		rep.Summary.TotalAPIs, rep.Summary.Tier1Green, rep.Summary.Tier2Yellow, rep.Summary.Tier3Orange, rep.Summary.Tier4Red, len(rep.Warnings), *outDir))
	return model.ExitOK
}

func cmdHub(ctx context.Context, args []string) int {
	if len(args) == 0 || args[0] != "sync" {
		fmt.Fprintln(os.Stderr, "usage: apim2apigee hub sync [flags]")
		return model.ExitUsage
	}
	fs := flag.NewFlagSet("hub sync", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	invPath := fs.String("inventory", "", "Path to inventory.json")
	assessPath := fs.String("assessment", "", "Optional path to assessment.json")
	project := fs.String("project", "", "API hub host GCP project ID")
	location := fs.String("location", "", "API hub location (e.g. us-central1)")
	endpoint := fs.String("apihub-endpoint", rest.DefaultAPIHubEndpoint, "API hub base URL (use https://apihub.<region>.rep.googleapis.com for DRZ)")
	pluginID := fs.String("plugin-id", hub.DefaultPluginID, "Custom USER_OWNED plugin ID")
	instID := fs.String("instance-id", "", "Plugin instance ID (default: apim-<service>)")
	dryRun := fs.Bool("dry-run", true, "Preview without calling API hub")
	execute := fs.Bool("execute", false, "Actually push changes to API hub (disables --dry-run)")
	noHub := fs.Bool("no-hub", false, "Escape hatch: skip API hub sync (for offline CI or unsupported strict-in-transit DRZ regions only)")
	asJSON := fs.Bool("json", false, "Emit JSON summary to stdout")
	if err := fs.Parse(args[1:]); err != nil {
		return model.ExitUsage
	}
	if *noHub {
		emit(*asJSON, map[string]any{"skipped": true, "reason": "no-hub flag set"}, "Skipped API hub sync (--no-hub).")
		return model.ExitOK
	}
	if *invPath == "" || *project == "" || *location == "" {
		fmt.Fprintln(os.Stderr, "error: --inventory, --project, and --location are required (or pass --no-hub)")
		return model.ExitUsage
	}
	inv, err := loadInventory(*invPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "load inventory: %v\n", err)
		return model.ExitRuntime
	}
	var rep *model.AssessmentReport
	if *assessPath != "" {
		rep, err = loadAssessment(*assessPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "load assessment: %v\n", err)
			return model.ExitRuntime
		}
	}
	isDryRun := *dryRun && !*execute
	var client *rest.Client
	if !isDryRun {
		client = rest.New(rest.GCloudTokenProvider{})
	}
	res, err := hub.Sync(ctx, client, hub.SyncConfig{
		Endpoint:         *endpoint,
		Project:          *project,
		Location:         *location,
		PluginID:         *pluginID,
		PluginInstanceID: *instID,
		InventoryDir:     filepath.Dir(*invPath),
		DryRun:           isDryRun,
	}, inv, rep)
	if err != nil {
		fmt.Fprintf(os.Stderr, "hub sync error: %v\n", err)
		return model.ExitRuntime
	}
	mode := "DRY-RUN"
	if !isDryRun {
		mode = "SYNCED"
	}
	emit(*asJSON, res, fmt.Sprintf("[%s] %d API(s) prepared for %s (%d spec(s) skipped)", mode, res.APIsSynced, res.PluginInstanceName, res.SpecsSkipped))
	return model.ExitOK
}

func cmdScaffold(args []string) int {
	fs := flag.NewFlagSet("scaffold", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	invPath := fs.String("inventory", "", "Path to inventory.json")
	assessPath := fs.String("assessment", "", "Optional path to assessment.json")
	outDir := fs.String("out", "out/proxies", "Output directory")
	corsWaiver := fs.Bool("allow-insecure-cors-waiver", false, "Allow CORS origin '*' with allow-credentials='true' (requires signed waiver)")
	asJSON := fs.Bool("json", false, "Emit JSON summary to stdout")
	if err := fs.Parse(args); err != nil {
		return model.ExitUsage
	}
	if *invPath == "" {
		fmt.Fprintln(os.Stderr, "error: --inventory is required")
		return model.ExitUsage
	}
	inv, err := loadInventory(*invPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "load inventory: %v\n", err)
		return model.ExitRuntime
	}
	var rep *model.AssessmentReport
	if *assessPath != "" {
		rep, err = loadAssessment(*assessPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "load assessment: %v\n", err)
			return model.ExitRuntime
		}
	}
	res, err := scaffold.Run(inv, rep, scaffold.Options{
		InventoryDir:            filepath.Dir(*invPath),
		OutDir:                  *outDir,
		AllowInsecureCORSWaiver: *corsWaiver,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "scaffold error: %v\n", err)
		return model.ExitValidation
	}
	emit(*asJSON, res, fmt.Sprintf("Scaffolded %d proxy(ies) and %d shared flow stub(s) in %s", len(res.Proxies), len(res.SharedFlows), *outDir))
	return model.ExitOK
}

func cmdValidate(ctx context.Context, args []string) int {
	fs := flag.NewFlagSet("validate", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	dir := fs.String("dir", "", "Directory containing scaffolded proxies (or a single proxy directory)")
	offline := fs.Bool("offline", false, "Skip server-side Apigee ?action=validate")
	strict := fs.Bool("strict", false, "Treat pending TODO and unresolved placeholder markers as errors")
	org := fs.String("org", "", "Apigee organization ID for server-side ?action=validate")
	endpoint := fs.String("apigee-endpoint", rest.DefaultApigeeEndpoint, "Apigee base URL (use https://<loc>-apigee.googleapis.com for DRZ)")
	asJSON := fs.Bool("json", false, "Emit JSON validation report to stdout")
	if err := fs.Parse(args); err != nil {
		return model.ExitUsage
	}
	if *dir == "" {
		fmt.Fprintln(os.Stderr, "error: --dir is required")
		return model.ExitUsage
	}
	var client *rest.Client
	if !*offline && *org != "" {
		client = rest.New(rest.GCloudTokenProvider{})
	}
	rep, err := validate.Run(ctx, client, validate.Options{
		Dir:            *dir,
		Offline:        *offline,
		Strict:         *strict,
		Org:            *org,
		ApigeeEndpoint: *endpoint,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "validate error: %v\n", err)
		return model.ExitRuntime
	}
	emit(*asJSON, rep, fmt.Sprintf("Checked %d proxy(ies): %d error(s), %d warning(s) (server=%t)",
		rep.ProxiesChecked, rep.Errors, rep.Warnings, rep.ServerChecked))
	if !*asJSON {
		for _, f := range rep.Findings {
			fmt.Fprintf(os.Stderr, "  [%s] %s (%s %s): %s\n", f.Severity, f.RuleID, f.Proxy, f.File, f.Message)
		}
	}
	if rep.Errors > 0 {
		return model.ExitValidation
	}
	return model.ExitOK
}

func loadInventory(path string) (*model.Inventory, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var inv model.Inventory
	if err := json.Unmarshal(data, &inv); err != nil {
		return nil, err
	}
	return &inv, nil
}

func loadAssessment(path string) (*model.AssessmentReport, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var rep model.AssessmentReport
	if err := json.Unmarshal(data, &rep); err != nil {
		return nil, err
	}
	return &rep, nil
}

func emit(asJSON bool, v any, human string) {
	if asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(v)
		return
	}
	fmt.Println(human)
}
