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

// Package model defines the canonical, secret-free inventory, assessment, and
// validation data structures shared across apim2apigee subcommands.
package model

import "time"

// Stable CLI exit codes.
const (
	ExitOK         = 0
	ExitRuntime    = 1
	ExitUsage      = 2
	ExitValidation = 3
	ExitGovernance = 4
)

// SchemaVersion identifies the inventory JSON layout produced by extract.
const SchemaVersion = "0.1"

// OfflineWatermark is stamped onto reports generated from offline fixtures.
const OfflineWatermark = "NOT VALIDATED AGAINST LIVE AZURE APIM"

// Inventory is the secret-free, PII-free representation of an extracted Azure
// APIM service (and its workspaces).
type Inventory struct {
	SchemaVersion            string          `json:"schemaVersion"`
	ExtractedAt              time.Time       `json:"extractedAt"`
	Source                   SourceInfo      `json:"source"`
	ValidatedAgainstLiveAPIM bool            `json:"validatedAgainstLiveApim"`
	Service                  ServiceMetadata `json:"service"`
	GlobalPolicy             *PolicyDoc      `json:"globalPolicy,omitempty"`
	APIs                     []API           `json:"apis"`
	VersionSets              []VersionSet    `json:"versionSets,omitempty"`
	Products                 []Product       `json:"products,omitempty"`
	Backends                 []Backend       `json:"backends,omitempty"`
	NamedValues              []NamedValue    `json:"namedValues,omitempty"`
	PolicyFragments          []PolicyDoc     `json:"policyFragments,omitempty"`
	Gateways                 []Gateway       `json:"gateways,omitempty"`
	Subscriptions            []Subscription  `json:"subscriptions,omitempty"`
	Workspaces               []Workspace     `json:"workspaces,omitempty"`
	RedactionCount           int             `json:"redactionCount"`
	Warnings                 []Warning       `json:"warnings,omitempty"`
}

// SourceInfo records how the inventory was obtained.
type SourceInfo struct {
	Kind           string `json:"kind"` // "arm" or "apiops"
	APIVersion     string `json:"apiVersion,omitempty"`
	Layout         string `json:"layout,omitempty"` // "apiops-legacy", "apiops-cli", "mixed"
	SubscriptionID string `json:"subscriptionId,omitempty"`
	ResourceGroup  string `json:"resourceGroup,omitempty"`
	ServiceName    string `json:"serviceName"`
	InputPath      string `json:"inputPath,omitempty"`
	IsOffline      bool   `json:"isOffline"`
}

// ServiceMetadata captures top-level APIM service attributes relevant to migration.
type ServiceMetadata struct {
	Name                string           `json:"name"`
	SKU                 string           `json:"sku,omitempty"`
	GatewayURL          string           `json:"gatewayUrl,omitempty"`
	VirtualNetworkType  string           `json:"virtualNetworkType,omitempty"`
	PublicNetworkAccess string           `json:"publicNetworkAccess,omitempty"`
	Hostnames           []HostnameConfig `json:"hostnames,omitempty"`
}

// HostnameConfig describes a custom hostname binding on APIM (no private keys).
type HostnameConfig struct {
	Type                       string `json:"type"`
	HostName                   string `json:"hostName"`
	CertificateSource          string `json:"certificateSource,omitempty"`
	KeyVaultID                 string `json:"keyVaultId,omitempty"`
	NegotiateClientCertificate bool   `json:"negotiateClientCertificate,omitempty"`
}

// API represents an extracted Azure APIM API.
type API struct {
	ID                        string            `json:"id"`
	Workspace                 string            `json:"workspace,omitempty"`
	DisplayName               string            `json:"displayName"`
	Description               string            `json:"description,omitempty"`
	Path                      string            `json:"path"`
	ServiceURL                string            `json:"serviceUrl,omitempty"`
	Type                      string            `json:"type"` // http, soap, graphql, grpc, websocket, odata, mcp
	Protocols                 []string          `json:"protocols,omitempty"`
	Revision                  string            `json:"revision,omitempty"`
	IsCurrent                 bool              `json:"isCurrent"`
	NonCurrentRevisions       []string          `json:"nonCurrentRevisions,omitempty"`
	APIVersion                string            `json:"apiVersion,omitempty"`
	APIVersionSetID           string            `json:"apiVersionSetId,omitempty"`
	VersioningScheme          string            `json:"versioningScheme,omitempty"` // Segment, Query, Header
	SubscriptionRequired      bool              `json:"subscriptionRequired"`
	SubscriptionKeyHeaderName string            `json:"subscriptionKeyHeaderName,omitempty"`
	SubscriptionKeyQueryName  string            `json:"subscriptionKeyQueryName,omitempty"`
	IsSOAPToREST              bool              `json:"isSoapToRest,omitempty"`
	IsSyntheticGraphQL        bool              `json:"isSyntheticGraphql,omitempty"`
	EstimatedMaxPayloadMB     float64           `json:"estimatedMaxPayloadMb,omitempty"`
	Spec                      *SpecRef          `json:"spec,omitempty"`
	Policy                    *PolicyDoc        `json:"policy,omitempty"`
	Operations                []Operation       `json:"operations,omitempty"`
	Products                  []string          `json:"products,omitempty"`
	Gateways                  []string          `json:"gateways,omitempty"` // includes "managed" when on built-in gateway
	Tags                      []string          `json:"tags,omitempty"`
	ResourceURI               string            `json:"resourceUri"`
	SourceSHA256              string            `json:"sourceSha256"`
	AdditionalAttributes      map[string]string `json:"additionalAttributes,omitempty"`
}

// SpecRef points to the extracted specification file stored alongside inventory.json.
type SpecRef struct {
	Format      string `json:"format"` // openapi, wsdl, graphql, proto, odata
	MediaType   string `json:"mediaType"`
	Relative    string `json:"relativePath"`
	SizeBytes   int64  `json:"sizeBytes"`
	IsYAML      bool   `json:"isYaml"`
	IsOpenAPI31 bool   `json:"isOpenApi31"`
	SHA256      string `json:"sha256"`
}

// Operation represents one APIM API operation.
type Operation struct {
	ID          string     `json:"id"`
	DisplayName string     `json:"displayName,omitempty"`
	Method      string     `json:"method"`
	URLTemplate string     `json:"urlTemplate"`
	Policy      *PolicyDoc `json:"policy,omitempty"`
}

// PolicyDoc holds normalized, redacted policy XML (always standards-compliant XML 1.0).
type PolicyDoc struct {
	ID          string `json:"id,omitempty"`
	Scope       string `json:"scope"` // global, workspace, product, api, operation, fragment
	Workspace   string `json:"workspace,omitempty"`
	XML         string `json:"xml"`
	SHA256      string `json:"sha256"`
	RelativeRef string `json:"relativeRef,omitempty"`
}

// VersionSet describes an APIM API version set.
type VersionSet struct {
	ID               string `json:"id"`
	Workspace        string `json:"workspace,omitempty"`
	DisplayName      string `json:"displayName"`
	VersioningScheme string `json:"versioningScheme"`
	VersionQueryName string `json:"versionQueryName,omitempty"`
	VersionHeader    string `json:"versionHeaderName,omitempty"`
}

// Product describes an APIM product.
type Product struct {
	ID                   string     `json:"id"`
	Workspace            string     `json:"workspace,omitempty"`
	DisplayName          string     `json:"displayName"`
	Description          string     `json:"description,omitempty"`
	SubscriptionRequired bool       `json:"subscriptionRequired"`
	ApprovalRequired     bool       `json:"approvalRequired"`
	State                string     `json:"state,omitempty"`
	APIs                 []string   `json:"apis,omitempty"`
	Policy               *PolicyDoc `json:"policy,omitempty"`
}

// Backend describes an APIM backend (credentials omitted).
type Backend struct {
	ID                string   `json:"id"`
	Workspace         string   `json:"workspace,omitempty"`
	Type              string   `json:"type,omitempty"` // Single, Pool
	Protocol          string   `json:"protocol,omitempty"`
	URL               string   `json:"url,omitempty"`
	HasCredentials    bool     `json:"hasCredentials,omitempty"`
	HasCircuitBreaker bool     `json:"hasCircuitBreaker,omitempty"`
	PoolMembers       []string `json:"poolMembers,omitempty"`
	PoolPriorityTiers int      `json:"poolPriorityTiers,omitempty"`
	ValidateCertChain *bool    `json:"validateCertificateChain,omitempty"`
	ValidateCertName  *bool    `json:"validateCertificateName,omitempty"`
}

// NamedValue describes an APIM named value. When Secret is true, Value is always empty.
type NamedValue struct {
	ID               string   `json:"id"`
	Workspace        string   `json:"workspace,omitempty"`
	DisplayName      string   `json:"displayName"`
	Secret           bool     `json:"secret"`
	Value            string   `json:"value,omitempty"` // Empty when Secret is true or redacted
	KeyVaultSecretID string   `json:"keyVaultSecretId,omitempty"`
	IdentityClientID string   `json:"identityClientId,omitempty"`
	HasExpression    bool     `json:"hasExpression,omitempty"`
	Tags             []string `json:"tags,omitempty"`
}

// Gateway describes an APIM self-hosted or workspace gateway.
type Gateway struct {
	ID          string   `json:"id"`
	Description string   `json:"description,omitempty"`
	Location    string   `json:"location,omitempty"`
	APIs        []string `json:"apis,omitempty"`
}

// Subscription captures metadata only (zero key material, zero user emails/names).
type Subscription struct {
	ID                 string `json:"id"`
	Workspace          string `json:"workspace,omitempty"`
	Scope              string `json:"scope"`
	State              string `json:"state"`
	OwnerRef           string `json:"ownerRef,omitempty"` // Opaque reference, never an email
	IsMaster           bool   `json:"isMaster,omitempty"`
	AllowTracing       bool   `json:"allowTracing,omitempty"`
	ExpirationDate     string `json:"expirationDate,omitempty"`
	CustomKeyHint      string `json:"customKeyHint,omitempty"` // Optional flag in offline fixtures (e.g. "invalid-chars")
	InvalidKeyDetected bool   `json:"invalidKeyDetected,omitempty"`
}

// Workspace represents an APIM workspace.
type Workspace struct {
	ID          string     `json:"id"`
	DisplayName string     `json:"displayName"`
	Policy      *PolicyDoc `json:"policy,omitempty"`
}

// SecretsManifest lists references to quarantined secrets and credentials without
// storing any plaintext secret values.
type SecretsManifest struct {
	SchemaVersion string             `json:"schemaVersion"`
	GeneratedAt   time.Time          `json:"generatedAt"`
	Entries       []SecretRefEntry   `json:"entries"`
	Subscriptions []SubscriptionSlot `json:"subscriptions,omitempty"`
}

// SecretRefEntry identifies one secret location in the source estate.
type SecretRefEntry struct {
	ID               string `json:"id"`
	Kind             string `json:"kind"` // named-value, keyvault-secret, redacted-literal, backend-credential, logger-credential
	Location         string `json:"location"`
	Placeholder      string `json:"placeholder,omitempty"`
	KeyVaultSecretID string `json:"keyVaultSecretId,omitempty"`
	Reason           string `json:"reason"`
	TargetHint       string `json:"targetHint"` // proxy-kvm, env-kvm, secret-manager
}

// SubscriptionSlot tracks migration readiness for one APIM subscription without keys.
type SubscriptionSlot struct {
	ID                 string `json:"id"`
	Workspace          string `json:"workspace,omitempty"`
	Scope              string `json:"scope"`
	State              string `json:"state"`
	Action             string `json:"action"` // migrate, skip-inactive, block-master, rotate-invalid-chars, revoke-before-bind
	Reason             string `json:"reason,omitempty"`
	InvalidKeyDetected bool   `json:"invalidKeyDetected,omitempty"`
}

// Warning is a just-in-time finding surfaced only when triggered.
type Warning struct {
	Code      string `json:"code"`
	Severity  string `json:"severity"` // INFO, WARN, ERROR
	Subject   string `json:"subject,omitempty"`
	Message   string `json:"message"`
	DocAnchor string `json:"docAnchor,omitempty"`
}

// AssessmentReport is the deterministic output of assess.
type AssessmentReport struct {
	SchemaVersion            string           `json:"schemaVersion"`
	GeneratedAt              time.Time        `json:"generatedAt"`
	ServiceName              string           `json:"serviceName"`
	ValidatedAgainstLiveAPIM bool             `json:"validatedAgainstLiveApim"`
	Watermark                string           `json:"watermark,omitempty"`
	Summary                  AssessmentCounts `json:"summary"`
	EnvMetering              EnvMeteringInfo  `json:"envMetering"`
	CapacityChecks           []CapacityCheck  `json:"capacityChecks"`
	APIs                     []APIAssessment  `json:"apis"`
	Warnings                 []Warning        `json:"warnings,omitempty"`
}

// AssessmentCounts aggregates portfolio-level totals.
type AssessmentCounts struct {
	TotalAPIs          int `json:"totalApis"`
	Tier1Green         int `json:"tier1Green"`
	Tier2Yellow        int `json:"tier2Yellow"`
	Tier3Orange        int `json:"tier3Orange"`
	Tier4Red           int `json:"tier4Red"`
	StandardEligible   int `json:"standardEligible"`
	ExtensibleRequired int `json:"extensibleRequired"`
	Workspaces         int `json:"workspaces"`
	PolicyFragments    int `json:"policyFragments"`
	Products           int `json:"products"`
	Subscriptions      int `json:"subscriptions"`
	Redactions         int `json:"redactions"`
}

// EnvMeteringInfo reflects environment-level Standard vs. Extensible impact.
type EnvMeteringInfo struct {
	GlobalPolicyHasExtensible bool   `json:"globalPolicyHasExtensible"`
	FlowHookRecommended       bool   `json:"flowHookRecommended"`
	Notes                     string `json:"notes"`
}

// CapacityCheck compares an observed count against an Apigee X limit.
type CapacityCheck struct {
	Metric   string `json:"metric"`
	Observed int    `json:"observed"`
	Limit    int    `json:"limit"`
	Status   string `json:"status"` // OK, WARN, EXCEEDED
	Note     string `json:"note,omitempty"`
}

// APIAssessment holds per-API complexity scoring and classification.
type APIAssessment struct {
	ID                  string   `json:"id"`
	Workspace           string   `json:"workspace,omitempty"`
	DisplayName         string   `json:"displayName"`
	TargetProxyName     string   `json:"targetProxyName"`
	BasePath            string   `json:"basePath"`
	Score               int      `json:"score"`
	Tier                int      `json:"tier"`      // 1..4
	TierLabel           string   `json:"tierLabel"` // Green, Yellow, Orange, Red
	Wave                int      `json:"wave"`      // 1..4
	Metering            string   `json:"metering"`  // Standard, Extensible
	MeteringReasons     []string `json:"meteringReasons,omitempty"`
	FlattenedStepCount  int      `json:"flattenedStepCount"`
	BaseOmitted         bool     `json:"baseOmitted,omitempty"`
	BaseReordered       bool     `json:"baseReordered,omitempty"`
	SelfHostedOnly      bool     `json:"selfHostedOnly,omitempty"`
	ScoreReasons        []string `json:"scoreReasons,omitempty"`
	Blockers            []string `json:"blockers,omitempty"`
	DetectedPolicies    []string `json:"detectedPolicies,omitempty"`
	UnsupportedPolicies []string `json:"unsupportedPolicies,omitempty"`
}

// ValidationFinding describes one static or server-side proxy validation issue.
type ValidationFinding struct {
	RuleID    string `json:"ruleId"`
	Severity  string `json:"severity"` // ERROR, WARN
	Proxy     string `json:"proxy"`
	File      string `json:"file,omitempty"`
	Message   string `json:"message"`
	DocAnchor string `json:"docAnchor,omitempty"`
}

// ValidationReport aggregates findings across validated proxy directories.
type ValidationReport struct {
	ProxiesChecked int                 `json:"proxiesChecked"`
	Errors         int                 `json:"errors"`
	Warnings       int                 `json:"warnings"`
	ServerChecked  bool                `json:"serverChecked"`
	Findings       []ValidationFinding `json:"findings,omitempty"`
}
