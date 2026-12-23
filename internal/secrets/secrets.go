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

// Package secrets implements the isolated, in-memory HTTPS broker for
// transferring Azure APIM secret named values, developer identities, and
// subscription keys into Apigee X. Plaintext secrets and developer emails are
// never written to disk, stdout, stderr, or returned error messages.
package secrets

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"github.com/ra2085/apim-to-apigee-migration/internal/extract"
	"github.com/ra2085/apim-to-apigee-migration/internal/rest"
)

const (
	// KeyModePreserve imports legacy APIM subscription keys alongside a newly
	// generated Apigee key (K_new) for optional dual-key rotation.
	KeyModePreserve = "preserve"
	// KeyModeRotatePre generates fresh Apigee keys without reading APIM secrets.
	KeyModeRotatePre = "rotate-pre"

	// DefaultKVMName stores migrated non-Key-Vault secret named values.
	DefaultKVMName = "apim-migrated-secrets"
	// DefaultAppGroupName owns apps created for ownerless APIM subscriptions.
	DefaultAppGroupName = "apim-migrated-shared"

	maxKeysPerApp = 10
)

var (
	// ErrInvalidKeyMode is returned when --key-mode is missing or unsupported.
	ErrInvalidKeyMode = errors.New("key-mode must be explicitly set to 'preserve' or 'rotate-pre'")
	// ErrAuditAckRequired is returned when preserve executes without acknowledging
	// GCP _Required Admin Activity audit-log exposure.
	ErrAuditAckRequired = errors.New("--ack-audit-log-exposure is required when executing --key-mode=preserve")

	secretPathSegRe = regexp.MustCompile(`/(keys|entries|developers)/[^/?:\s"]+`)
)

// Config controls an isolated secrets-sync run.
type Config struct {
	ARMEndpoint         string
	APIVersion          string
	SubscriptionID      string
	ResourceGroup       string
	ServiceName         string
	ApigeeEndpoint      string
	Org                 string
	Env                 string
	KVMName             string
	DefaultAppGroup     string
	KeyMode             string            // Required: "preserve" or "rotate-pre"
	SingleKey           bool              // In preserve mode, delete auto-generated K_new after import.
	AckAuditLogExposure bool              // Required in preserve mode when DryRun is false.
	SkipNamedValues     bool              // Skip secret named value sync.
	SkipSubscriptions   bool              // Skip developer and subscription key sync.
	ProductMap          map[string]string // Optional APIM product ID (or ws/productID or scope) -> Apigee API Product name.
	DryRun              bool
}

// Result contains opaque counts and non-sensitive warnings only (zero secrets or PII).
type Result struct {
	KeyMode              string   `json:"keyMode"`
	SingleKey            bool     `json:"singleKey,omitempty"`
	DryRun               bool     `json:"dryRun"`
	NamedValuesSynced    int      `json:"namedValuesSynced"`
	NamedValuesDeferred  int      `json:"namedValuesDeferredKV,omitempty"`
	DevelopersEnsured    int      `json:"developersEnsured"`
	AppGroupsEnsured     int      `json:"appGroupsEnsured"`
	AppsEnsured          int      `json:"appsEnsured"`
	KeysImported         int      `json:"keysImported"`
	KeysGenerated        int      `json:"keysGenerated"`
	KeysExisting         int      `json:"keysExisting,omitempty"`
	KeysRevoked          int      `json:"keysRevoked,omitempty"`
	KeysDeleted          int      `json:"keysDeleted,omitempty"`
	KeysInvalid          int      `json:"keysInvalid,omitempty"`
	KeysColliding        int      `json:"keysColliding,omitempty"`
	MasterBlocked        int      `json:"masterBlocked,omitempty"`
	SubscriptionsSkipped int      `json:"subscriptionsSkipped,omitempty"`
	Warnings             []string `json:"warnings,omitempty"`
}

// PreflightChecklist returns the copy-paste org-admin gcloud checklist to review
// before importing raw keys into Apigee X.
func PreflightChecklist(org string) string {
	proj := strings.TrimSpace(org)
	if proj == "" {
		proj = "YOUR_APIGEE_PROJECT"
	}
	return fmt.Sprintf(`Audit-Log Pre-Flight Checklist (--key-mode=preserve)

Apigee key write APIs (create, product bind, revoke, update, and delete) write
Admin Activity audit logs containing the resource path keys/{key} to the
project's _Required bucket for 400 days. _Required logs cannot be shortened,
deleted, or excluded, and are readable by roles/viewer, roles/editor,
roles/owner, and roles/logging.viewer. Custom sinks (SIEM, BigQuery, GCS) and
_Default can add exclusion filters on protoPayload.methodName.

Run with an org/project admin before importing live production keys:

  # 1. Inspect custom log sinks (add exclusions on key write methods to avoid downstream fan-out)
  gcloud logging sinks list --project=%s
  gcloud logging sinks list --organization=YOUR_ORG_ID

  # 2. Inspect principals able to read _Required Admin Activity logs
  gcloud projects get-iam-policy %s \
    --flatten="bindings[].members" \
    --filter="bindings.role:(roles/viewer OR roles/editor OR roles/owner OR roles/logging.viewer)" \
    --format="table(bindings.role,bindings.members)"

After reviewing (and using synthetic keys for POCs), re-run with
--ack-audit-log-exposure, or choose --key-mode=rotate-pre to avoid sending
legacy keys to Apigee.
`, proj, proj)
}

type armPage struct {
	Value    []json.RawMessage `json:"value"`
	NextLink string            `json:"nextLink"`
}

type armScope struct {
	workspace string
	prefix    string
}

type apigeeAppResp struct {
	Name        string `json:"name"`
	Credentials []struct {
		ConsumerKey string `json:"consumerKey"`
		Status      string `json:"status"`
	} `json:"credentials"`
}

// Sync transfers secret named values, developers, and subscription keys directly
// over HTTPS in memory. In DryRun mode it never invokes :listValue or :listSecrets.
func Sync(ctx context.Context, azClient, apigeeClient *rest.Client, cfg Config) (*Result, error) {
	if cfg.KeyMode != KeyModePreserve && cfg.KeyMode != KeyModeRotatePre {
		return nil, ErrInvalidKeyMode
	}
	if cfg.KeyMode == KeyModePreserve && !cfg.DryRun && !cfg.AckAuditLogExposure {
		return nil, ErrAuditAckRequired
	}
	if azClient == nil {
		return nil, errors.New("azure REST client is required")
	}
	if !cfg.DryRun && apigeeClient == nil {
		return nil, errors.New("apigee REST client is required when executing")
	}

	armBase, err := rest.NormalizeBaseURL(fallback(cfg.ARMEndpoint, rest.DefaultARMEndpoint))
	if err != nil {
		return nil, err
	}
	apigeeBase, err := rest.NormalizeBaseURL(fallback(cfg.ApigeeEndpoint, rest.DefaultApigeeEndpoint))
	if err != nil {
		return nil, err
	}

	for _, pair := range [][2]string{
		{"subscription", cfg.SubscriptionID},
		{"resource-group", cfg.ResourceGroup},
		{"service", cfg.ServiceName},
		{"org", cfg.Org},
	} {
		if err := extract.SafeID(pair[1]); err != nil {
			return nil, fmt.Errorf("invalid %s: %w", pair[0], err)
		}
	}

	kvmName := fallback(cfg.KVMName, DefaultKVMName)
	if !cfg.SkipNamedValues {
		if err := extract.SafeID(cfg.Env); err != nil {
			return nil, fmt.Errorf("invalid env (required unless --skip-named-values): %w", err)
		}
		if err := extract.SafeID(kvmName); err != nil {
			return nil, fmt.Errorf("invalid kvm-name: %w", err)
		}
	}
	defaultAG := fallback(cfg.DefaultAppGroup, DefaultAppGroupName)
	if !cfg.SkipSubscriptions {
		if err := extract.SafeID(defaultAG); err != nil {
			return nil, fmt.Errorf("invalid default-appgroup: %w", err)
		}
	}

	apiVer := fallback(cfg.APIVersion, extract.DefaultARMVersion)
	svcPrefix := fmt.Sprintf("%s/subscriptions/%s/resourceGroups/%s/providers/Microsoft.ApiManagement/service/%s",
		armBase, url.PathEscape(cfg.SubscriptionID), url.PathEscape(cfg.ResourceGroup), url.PathEscape(cfg.ServiceName))
	orgURL := fmt.Sprintf("%s/v1/organizations/%s", apigeeBase, url.PathEscape(cfg.Org))

	res := &Result{
		KeyMode:   cfg.KeyMode,
		SingleKey: cfg.SingleKey,
		DryRun:    cfg.DryRun,
	}
	if cfg.KeyMode == KeyModePreserve {
		res.Warnings = append(res.Warnings, "preserve mode: create, bind, revoke, update, and delete calls write keys/{key} to _Required Admin Activity logs for 400 days.")
		if cfg.SingleKey {
			res.Warnings = append(res.Warnings, "single-key enabled: newly generated initial app keys (K_new) are deleted after importing legacy keys; keep dual-key mode (default) if you want zero-downtime rotation later.")
		}
	}

	scopes := []armScope{{workspace: "", prefix: svcPrefix}}
	wsItems, err := listAllARM(ctx, azClient, armBase, withAPIVersion(svcPrefix+"/workspaces", apiVer))
	if err != nil {
		if !rest.IsNotFound(err) && !rest.IsForbidden(err) {
			return nil, safeErr("list workspaces", err)
		}
	} else {
		for _, raw := range wsItems {
			var it struct {
				Name string `json:"name"`
			}
			if json.Unmarshal(raw, &it) == nil && extract.SafeID(it.Name) == nil {
				scopes = append(scopes, armScope{
					workspace: it.Name,
					prefix:    svcPrefix + "/workspaces/" + url.PathEscape(it.Name),
				})
			}
		}
	}

	if !cfg.SkipNamedValues {
		if err := syncNamedValues(ctx, azClient, apigeeClient, armBase, orgURL, cfg.Env, kvmName, apiVer, scopes, cfg.DryRun, res); err != nil {
			return nil, err
		}
	}
	if !cfg.SkipSubscriptions {
		if err := syncSubscriptions(ctx, azClient, apigeeClient, armBase, svcPrefix, orgURL, defaultAG, apiVer, scopes, cfg, res); err != nil {
			return nil, err
		}
	}
	return res, nil
}

func syncNamedValues(ctx context.Context, azClient, apigeeClient *rest.Client, armBase, orgURL, env, kvmName, apiVer string, scopes []armScope, dryRun bool, res *Result) error {
	kvmURL := fmt.Sprintf("%s/environments/%s/keyvaluemaps/%s", orgURL, url.PathEscape(env), url.PathEscape(kvmName))
	kvmVerified := false
	warnedWorkspaceKVM := false

	for _, sc := range scopes {
		items, err := listAllARM(ctx, azClient, armBase, withAPIVersion(sc.prefix+"/namedValues", apiVer))
		if err != nil {
			if rest.IsNotFound(err) || rest.IsForbidden(err) {
				continue
			}
			return safeErr("list named values", err)
		}
		for _, raw := range items {
			var it struct {
				Name       string `json:"name"`
				Properties struct {
					Secret   bool `json:"secret"`
					KeyVault *struct {
						SecretIdentifier string `json:"secretIdentifier"`
					} `json:"keyVault"`
				} `json:"properties"`
			}
			if json.Unmarshal(raw, &it) != nil || extract.SafeID(it.Name) != nil {
				continue
			}
			if it.Properties.KeyVault != nil && strings.TrimSpace(it.Properties.KeyVault.SecretIdentifier) != "" {
				res.NamedValuesDeferred++
				res.Warnings = append(res.Warnings, fmt.Sprintf("namedValue %s: Key Vault-backed secret skipped in Phase 1B; migrate directly into Secret Manager or wait for Phase 2.", scopedLabel(sc.workspace, it.Name)))
				continue
			}
			if !it.Properties.Secret {
				continue
			}
			entryKey := it.Name
			if sc.workspace != "" {
				entryKey = sc.workspace + "__" + it.Name
				if !warnedWorkspaceKVM {
					warnedWorkspaceKVM = true
					res.Warnings = append(res.Warnings, fmt.Sprintf("Workspace secret named values are written into shared environment KVM %q; move isolated workspace secrets to proxy-scoped KVMs or dedicated environments.", kvmName))
				}
			}
			if dryRun {
				res.NamedValuesSynced++
				continue
			}
			if !kvmVerified {
				if err := ensureMaskedKVM(ctx, apigeeClient, orgURL, env, kvmName, kvmURL); err != nil {
					return err
				}
				kvmVerified = true
			}
			var valResp struct {
				Value string `json:"value"`
			}
			listValURL := withAPIVersion(sc.prefix+"/namedValues/"+url.PathEscape(it.Name)+"/listValue", apiVer)
			if err := azClient.DoJSON(ctx, "POST", listValURL, nil, &valResp); err != nil {
				return safeErr("read named value "+scopedLabel(sc.workspace, it.Name), err)
			}
			entryBody := map[string]string{
				"name":  entryKey,
				"value": valResp.Value,
			}
			err := apigeeClient.DoJSON(ctx, "POST", kvmURL+"/entries", entryBody, nil)
			if err != nil {
				if rest.IsConflict(err) {
					putURL := kvmURL + "/entries/" + url.PathEscape(entryKey)
					if putErr := apigeeClient.DoJSON(ctx, "PUT", putURL, entryBody, nil); putErr != nil {
						return safeErr("update KVM entry "+scopedLabel(sc.workspace, it.Name), putErr)
					}
				} else {
					return safeErr("create KVM entry "+scopedLabel(sc.workspace, it.Name), err)
				}
			}
			res.NamedValuesSynced++
		}
	}
	return nil
}

func ensureMaskedKVM(ctx context.Context, client *rest.Client, orgURL, env, kvmName, kvmURL string) error {
	var kvm struct {
		Name         string `json:"name"`
		Encrypted    bool   `json:"encrypted"`
		MaskedValues bool   `json:"maskedValues"`
	}
	err := client.DoJSON(ctx, "GET", kvmURL, nil, &kvm)
	if rest.IsNotFound(err) {
		createURL := fmt.Sprintf("%s/environments/%s/keyvaluemaps", orgURL, url.PathEscape(env))
		body := map[string]any{
			"name":         kvmName,
			"encrypted":    true,
			"maskedValues": true,
		}
		if createErr := client.DoJSON(ctx, "POST", createURL, body, nil); createErr != nil {
			return safeErr("create masked KVM "+kvmName, createErr)
		}
		if getErr := client.DoJSON(ctx, "GET", kvmURL, nil, &kvm); getErr != nil {
			return safeErr("verify masked KVM "+kvmName, getErr)
		}
	} else if err != nil {
		return safeErr("get KVM "+kvmName, err)
	}
	if !kvm.MaskedValues {
		return fmt.Errorf("refusing to write secrets into KVM %q: maskedValues is false (recreate or enable masking first)", kvmName)
	}
	return nil
}

func syncSubscriptions(ctx context.Context, azClient, apigeeClient *rest.Client, armBase, svcPrefix, orgURL, defaultAG, apiVer string, scopes []armScope, cfg Config, res *Result) error {
	// In-memory caches only; never serialized or logged.
	devEmailByUserID := map[string]string{}
	devEnsured := map[string]bool{}
	appGroupEnsured := false
	seenKeys := map[string]string{} // raw key -> subscription label (collision check only)

	for _, sc := range scopes {
		items, err := listAllARM(ctx, azClient, armBase, withAPIVersion(sc.prefix+"/subscriptions", apiVer))
		if err != nil {
			if rest.IsNotFound(err) || rest.IsForbidden(err) {
				continue
			}
			return safeErr("list subscriptions", err)
		}
		for _, raw := range items {
			var it struct {
				Name       string `json:"name"`
				Properties struct {
					Scope   string `json:"scope"`
					State   string `json:"state"`
					OwnerID string `json:"ownerId"`
				} `json:"properties"`
			}
			if json.Unmarshal(raw, &it) != nil || extract.SafeID(it.Name) != nil {
				continue
			}
			subLabel := scopedLabel(sc.workspace, it.Name)
			if strings.EqualFold(it.Name, "master") {
				res.MasterBlocked++
				res.Warnings = append(res.Warnings, fmt.Sprintf("subscription %s: blocked built-in all-access master subscription; rotate instead of migrating.", subLabel))
				continue
			}
			state := strings.ToLower(fallback(it.Properties.State, "active"))
			switch state {
			case "rejected", "cancelled", "expired":
				res.SubscriptionsSkipped++
				continue
			case "submitted":
				res.SubscriptionsSkipped++
				res.Warnings = append(res.Warnings, fmt.Sprintf("subscription %s: skipped submitted (pending approval) subscription; recreate via a manual-approval API Product.", subLabel))
				continue
			}
			isSuspended := state == "suspended"

			products := resolveProducts(sc.workspace, it.Properties.Scope, cfg.ProductMap)
			if len(products) == 0 {
				res.Warnings = append(res.Warnings, fmt.Sprintf("subscription %s: scope %q did not map to an Apigee API Product; provide --product-map to bind products automatically.", subLabel, it.Properties.Scope))
			}

			appName := sanitizeAppName("apim-" + strings.ReplaceAll(subLabel, "/", "-"))
			attrs := []map[string]string{
				{"name": "apim_subscription_id", "value": subLabel},
			}
			if sc.workspace != "" {
				attrs = append(attrs, map[string]string{"name": "apim_workspace", "value": sc.workspace})
			}

			if cfg.DryRun {
				res.AppsEnsured++
				if cfg.KeyMode == KeyModeRotatePre {
					res.KeysGenerated++
				} else {
					res.KeysImported++
				}
				continue
			}

			// In preserve mode, read and validate keys before creating or touching the Apigee app.
			var legacyKeys []string
			if cfg.KeyMode == KeyModePreserve {
				var secResp struct {
					PrimaryKey   string `json:"primaryKey"`
					SecondaryKey string `json:"secondaryKey"`
				}
				secURL := withAPIVersion(sc.prefix+"/subscriptions/"+url.PathEscape(it.Name)+"/listSecrets", apiVer)
				if err := azClient.DoJSON(ctx, "POST", secURL, nil, &secResp); err != nil {
					return safeErr("read subscription secrets for "+subLabel, err)
				}
				candidates := uniqueNonEmpty(secResp.PrimaryKey, secResp.SecondaryKey)
				invalid := false
				collided := false
				for _, k := range candidates {
					if !extract.IsValidApigeeKey(k) {
						invalid = true
					} else if prev, exists := seenKeys[k]; exists && prev != subLabel {
						collided = true
					}
				}
				if invalid {
					res.KeysInvalid++
					res.Warnings = append(res.Warnings, fmt.Sprintf("subscription %s: skipped because a key violates Apigee syntax [A-Za-z0-9_-] (1..2048 bytes); rotate with --key-mode=rotate-pre.", subLabel))
					continue
				}
				if collided {
					res.KeysColliding++
					res.Warnings = append(res.Warnings, fmt.Sprintf("subscription %s: skipped due to duplicate key colliding with another subscription; rotate with --key-mode=rotate-pre.", subLabel))
					continue
				}
				for _, k := range candidates {
					seenKeys[k] = subLabel
				}
				legacyKeys = candidates
			}

			// Resolve Developer or AppGroup container (1 subscription = 1 app).
			var appsBaseURL string
			if uid := trailingSegment(it.Properties.OwnerID, "users"); uid != "" {
				if err := extract.SafeID(uid); err != nil {
					return fmt.Errorf("subscription %s: invalid owner user id", subLabel)
				}
				email, ok := devEmailByUserID[uid]
				if !ok {
					uResp, err := getARMUser(ctx, azClient, svcPrefix, uid, apiVer)
					if err != nil {
						return safeErr("read owner for "+subLabel, err)
					}
					if strings.TrimSpace(uResp.Email) == "" {
						res.SubscriptionsSkipped++
						res.Warnings = append(res.Warnings, fmt.Sprintf("subscription %s: owner record has no email; skipped.", subLabel))
						continue
					}
					email = strings.TrimSpace(uResp.Email)
					devEmailByUserID[uid] = email
					if !devEnsured[email] {
						if err := ensureDeveloper(ctx, apigeeClient, orgURL, uid, email, uResp.FirstName, uResp.LastName); err != nil {
							return safeErr("ensure developer for "+subLabel, err)
						}
						devEnsured[email] = true
						res.DevelopersEnsured++
					}
				}
				appsBaseURL = fmt.Sprintf("%s/developers/%s/apps", orgURL, url.PathEscape(email))
			} else {
				if !appGroupEnsured {
					if err := ensureAppGroup(ctx, apigeeClient, orgURL, defaultAG); err != nil {
						return safeErr("ensure appgroup "+defaultAG, err)
					}
					appGroupEnsured = true
					res.AppGroupsEnsured++
				}
				appsBaseURL = fmt.Sprintf("%s/appgroups/%s/apps", orgURL, url.PathEscape(defaultAG))
			}

			app, created, err := ensureApp(ctx, apigeeClient, appsBaseURL, appName, attrs)
			if err != nil {
				return safeErr("ensure app for "+subLabel, err)
			}
			res.AppsEnsured++

			existingKeys := map[string]bool{}
			var autoKeys []string
			for _, cred := range app.Credentials {
				if cred.ConsumerKey == "" {
					continue
				}
				existingKeys[cred.ConsumerKey] = true
				if created {
					autoKeys = append(autoKeys, cred.ConsumerKey)
				}
			}
			if created {
				res.KeysGenerated += len(autoKeys)
			}

			keysURL := appsBaseURL + "/" + url.PathEscape(appName) + "/keys"

			if cfg.KeyMode == KeyModeRotatePre {
				for _, ak := range autoKeys {
					if isSuspended {
						if err := revokeKey(ctx, apigeeClient, keysURL, ak); err != nil {
							return safeErr("revoke generated key for "+subLabel, err)
						}
						res.KeysRevoked++
					}
					if len(products) > 0 {
						if err := bindKeyProducts(ctx, apigeeClient, keysURL, ak, products); err != nil {
							return safeErr("bind products for "+subLabel, err)
						}
					}
				}
				continue
			}

			// preserve mode: check 10 keys/app ceiling.
			toCreate := 0
			for _, k := range legacyKeys {
				if !existingKeys[k] {
					toCreate++
				}
			}
			if len(existingKeys)+toCreate > maxKeysPerApp {
				res.Warnings = append(res.Warnings, fmt.Sprintf("subscription %s: app %s would exceed %d keys/app; skipped.", subLabel, appName, maxKeysPerApp))
				continue
			}

			for _, k := range legacyKeys {
				if existingKeys[k] {
					res.KeysExisting++
				} else {
					secretVal, err := randomConsumerSecret()
					if err != nil {
						return fmt.Errorf("generate consumerSecret: %w", err)
					}
					body := map[string]string{
						"consumerKey":    k,
						"consumerSecret": secretVal,
					}
					if err := apigeeClient.DoJSON(ctx, "POST", keysURL, body, nil); err != nil {
						if rest.IsConflict(err) {
							res.KeysExisting++
						} else {
							return safeErr("import key for "+subLabel, err)
						}
					} else {
						res.KeysImported++
					}
				}
				// Newly created keys start approved; revoke with empty application/octet-stream
				// body before attaching API Products for suspended subscriptions.
				if isSuspended {
					if err := revokeKey(ctx, apigeeClient, keysURL, k); err != nil {
						return safeErr("revoke imported key for "+subLabel, err)
					}
					res.KeysRevoked++
				}
				if len(products) > 0 {
					if err := bindKeyProducts(ctx, apigeeClient, keysURL, k, products); err != nil {
						return safeErr("bind products for "+subLabel, err)
					}
				}
			}

			for _, ak := range autoKeys {
				if cfg.SingleKey {
					delURL := keysURL + "/" + url.PathEscape(ak)
					if err := apigeeClient.DoJSON(ctx, "DELETE", delURL, nil, nil); err != nil {
						return safeErr("delete auto-generated key for "+subLabel, err)
					}
					res.KeysDeleted++
				} else {
					if isSuspended {
						if err := revokeKey(ctx, apigeeClient, keysURL, ak); err != nil {
							return safeErr("revoke auto-generated key for "+subLabel, err)
						}
						res.KeysRevoked++
					}
					if len(products) > 0 {
						if err := bindKeyProducts(ctx, apigeeClient, keysURL, ak, products); err != nil {
							return safeErr("bind products to auto-generated key for "+subLabel, err)
						}
					}
				}
			}
		}
	}
	return nil
}

type armUser struct {
	Email     string
	FirstName string
	LastName  string
}

func getARMUser(ctx context.Context, client *rest.Client, svcPrefix, uid, apiVer string) (armUser, error) {
	var resp struct {
		Properties struct {
			Email     string `json:"email"`
			FirstName string `json:"firstName"`
			LastName  string `json:"lastName"`
		} `json:"properties"`
	}
	u := withAPIVersion(svcPrefix+"/users/"+url.PathEscape(uid), apiVer)
	if err := client.DoJSON(ctx, "GET", u, nil, &resp); err != nil {
		return armUser{}, err
	}
	return armUser{
		Email:     resp.Properties.Email,
		FirstName: resp.Properties.FirstName,
		LastName:  resp.Properties.LastName,
	}, nil
}

func ensureDeveloper(ctx context.Context, client *rest.Client, orgURL, uid, email, firstName, lastName string) error {
	u := fmt.Sprintf("%s/developers/%s", orgURL, url.PathEscape(email))
	if err := client.DoJSON(ctx, "GET", u, nil, nil); err == nil {
		return nil
	} else if !rest.IsNotFound(err) {
		return err
	}
	body := map[string]string{
		"email":     email,
		"firstName": fallback(strings.TrimSpace(firstName), "API"),
		"lastName":  fallback(strings.TrimSpace(lastName), "User"),
		"userName":  uid,
	}
	err := client.DoJSON(ctx, "POST", orgURL+"/developers", body, nil)
	if rest.IsConflict(err) {
		return nil
	}
	return err
}

func ensureAppGroup(ctx context.Context, client *rest.Client, orgURL, name string) error {
	u := fmt.Sprintf("%s/appgroups/%s", orgURL, url.PathEscape(name))
	if err := client.DoJSON(ctx, "GET", u, nil, nil); err == nil {
		return nil
	} else if !rest.IsNotFound(err) {
		return err
	}
	body := map[string]string{
		"name":        name,
		"displayName": "Migrated APIM Shared Subscriptions",
	}
	err := client.DoJSON(ctx, "POST", orgURL+"/appgroups", body, nil)
	if rest.IsConflict(err) {
		return nil
	}
	return err
}

func ensureApp(ctx context.Context, client *rest.Client, appsBaseURL, appName string, attrs []map[string]string) (apigeeAppResp, bool, error) {
	var app apigeeAppResp
	u := appsBaseURL + "/" + url.PathEscape(appName)
	err := client.DoJSON(ctx, "GET", u, nil, &app)
	if err == nil {
		return app, false, nil
	}
	if !rest.IsNotFound(err) {
		return app, false, err
	}
	body := map[string]any{
		"name":       appName,
		"attributes": attrs,
	}
	if err := client.DoJSON(ctx, "POST", appsBaseURL, body, &app); err != nil {
		return app, false, err
	}
	return app, true, nil
}

func revokeKey(ctx context.Context, client *rest.Client, keysURL, key string) error {
	u := keysURL + "/" + url.PathEscape(key) + "?action=revoke"
	_, err := client.DoWithContentType(ctx, "POST", u, "application/octet-stream", nil)
	return err
}

func bindKeyProducts(ctx context.Context, client *rest.Client, keysURL, key string, products []string) error {
	u := keysURL + "/" + url.PathEscape(key)
	body := map[string]any{
		"apiProducts": products,
	}
	return client.DoJSON(ctx, "POST", u, body, nil)
}

func randomConsumerSecret() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func resolveProducts(workspace, scope string, productMap map[string]string) []string {
	s := strings.TrimSpace(scope)
	if s == "" {
		return nil
	}
	if mapped, ok := productMap[s]; ok && strings.TrimSpace(mapped) != "" {
		return []string{strings.TrimSpace(mapped)}
	}
	if pid := trailingSegment(s, "products"); pid != "" {
		if workspace != "" {
			if mapped, ok := productMap[workspace+"/"+pid]; ok && strings.TrimSpace(mapped) != "" {
				return []string{strings.TrimSpace(mapped)}
			}
		}
		if mapped, ok := productMap[pid]; ok && strings.TrimSpace(mapped) != "" {
			return []string{strings.TrimSpace(mapped)}
		}
		return []string{pid}
	}
	return nil
}

func trailingSegment(resourcePath, collection string) string {
	parts := strings.Split(strings.Trim(strings.TrimSpace(resourcePath), "/"), "/")
	if len(parts) >= 2 && strings.EqualFold(parts[len(parts)-2], collection) {
		return parts[len(parts)-1]
	}
	return ""
}

func uniqueNonEmpty(vals ...string) []string {
	seen := map[string]bool{}
	var out []string
	for _, v := range vals {
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	return out
}

func safeErr(action string, err error) error {
	var se *rest.HTTPStatusError
	if errors.As(err, &se) {
		// Omit response snippet and redact key/entry/developer path segments.
		return fmt.Errorf("%s: %s %s returned HTTP %d", action, se.Method, redactSecretPath(se.URL), se.StatusCode)
	}
	return fmt.Errorf("%s: %s", action, redactSecretPath(err.Error()))
}

func redactSecretPath(s string) string {
	return secretPathSegRe.ReplaceAllString(s, "/$1/REDACTED")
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

func scopedLabel(workspace, id string) string {
	if workspace == "" {
		return id
	}
	return workspace + "/" + id
}

func sanitizeAppName(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		out = "apim-app"
	}
	if len(out) > 64 {
		out = strings.TrimRight(out[:64], "-")
	}
	return out
}

func fallback(v, def string) string {
	if strings.TrimSpace(v) == "" {
		return def
	}
	return v
}
