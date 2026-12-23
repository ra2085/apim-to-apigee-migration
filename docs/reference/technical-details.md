# Technical Details

Implementation notes, current verification coverage, and formulas kept separate from the main migration guides.

## Verification Status

| Surface | Current Coverage | Notes |
| :--- | :--- | :--- |
| Go CLI (`extract`, `assess`, `hub sync`, `scaffold`, `validate`, `secrets-sync`) | Unit tests (`httptest`) + offline fixture checks | Pure Go standard library, zero external Go module dependencies. |
| Apigee X + API hub Terraform (`poc-quickstart`, `prod-shared-vpc`) | Official docs + CI `terraform validate` | Not yet applied against a live GCP project; test in a POC project first. |
| Azure APIM extraction | Static offline fixtures + `httptest` + Microsoft docs | **Not yet validated against a live Azure APIM tenant.** |
| Tier 4 C#, networking, cutover | Manual review required | Scaffolding only; review before production use. |

Found a mismatch against a real Azure APIM export? Open an issue using the [live APIM discrepancy template](https://github.com/ra2085/apim-to-apigee-migration/blob/main/.github/ISSUE_TEMPLATE/live-apim-discrepancy.md) with redacted payloads only.

## Bundle Format and YAML Options

`apim2apigee scaffold` emits **native Apigee XML bundles** (`apiproxy/` and `sharedflowbundle/`). This format supports every Apigee X feature needed during migration: shared flows, binary `.jar` resources, proxy-level streaming properties, conditional flows, `PostClientFlow`, `EventFlow` keep-alive and error elements, and local validation.

- **Editing migrated bundles:** Teams maintaining complex or migrated proxies work with standard Apigee proxy bundles (assisted by the pinned `apigee-samples` agent skills).
- **Converting to YAML:** Teams that prefer YAML in Git can run `apigee/apigee-go-gen transform` externally on generated bundles.
- **Net-new APIs:** For simple new REST or AI proxies created after migration, teams can use Apigee Feature Templates (`gcloud apigee apis import --from-template`).

## Azure Extraction Details

- **Offline APIOps exports:** `extract --from-apiops` accepts both legacy `Azure/apiops` folders (space-separated: `named values/`, `policy fragments/`, `version sets/`) and `Azure/apiops-cli` folders (camelCase: `namedValues/`, `policyFragments/`, `versionSets/`).
- **Live ARM REST:** `extract` queries Azure ARM (`api-version=2024-05-01`), requests `?format=xml` for policies, and enumerates `/workspaces/{ws}/...`. It never calls `:listSecrets` or `:listValue`.
- **Redaction:** `extract` runs structural XML redaction over sensitive attributes and elements, applies a residual regex check, strips OpenAPI JSON `example`/`examples`, and omits user emails and names.

## API hub Sync Details

- When creating new records, `hub sync --execute` creates a custom `USER_OWNED` plugin (`apim2apigee`), a plugin instance, and `API`-scoped migration attributes, then sends one API per `:collectApiData` call.
- Raw specs larger than **7 MiB** are skipped with a warning to stay within API hub's 10 MB limit after base64 expansion.
- Against a live ARM inventory, `hub sync` calls `ListPluginInstances` to look for an existing `system-azure-apim` instance matching the same Azure service. If found, it switches to `--enrich-only` and patches only `API`-scoped `migration-*` attributes.
- **Override flags:** `--enrich-only` (force metadata-only updates), `--tenant-id` (disambiguate matching service names), `--no-detect-system-plugin` (skip auto-detection), and `--no-hub` (escape hatch for offline CI or strict-in-transit DRZ regions, since API hub does not support creating plugin instances on DRZ-enabled Apigee orgs).

## Standard Apigee X Policies

The 18 policies eligible for Standard proxy metering are:

`AccessControl`, `AssertCondition`, `CORS`, `DecodeJWT`, `ExternalCallout`, `GraphQL`, `HMAC`, `HTTPModifier`, `JSONtoXML`, `MessageValidation`, `OASValidation`, `PublishMessage`, `RaiseFault`, `ReadPropertySet`, `SpikeArrest`, `VerifyIAM`, `VerifyJWT`, and `XMLtoJSON`.

## Networking Formulas and Notes

- **Terraform module source:** `apigee/terraform-modules` was archived on January 5, 2026. The Terraform examples compose pinned `GoogleCloudPlatform/cloud-foundation-fabric` (`v61.0.0`) modules directly instead of forking modules.
- **VPC-peered container sizing:** Under VPC peering (required when VPC-SC protects the Apigee project), plan `/22` plus `/28` per instance, typically inside a `/20` to `/16` allocation, and export custom routes.
- **Regional External ALB / Internal ALB:** Regional External ALB and Internal ALB require self-managed certificates (Internal ALB also needs a `REGIONAL_MANAGED_PROXY` subnet).
- **Static NAT IP sizing:**

  ```text
  S = ceil((150 + T) * B)
  N = max(4096 * E, ceil((512 / 75) * R)) + 6144
  I = ceil(max(S, N) / 64512)
  ```

  For example, 1,000 TPS at 0.1s latency to a single Azure IP requires `I = 3` static NAT IPs.

- **Key-audit Field-Level ACLs:** Cloud Logging Field-Level ACLs (`logging.fields.access`) can restrict `protoPayload` leaf fields, but they are incompatible with Log Analytics, ignored by linked BigQuery datasets, and hide `resourceName` across all Admin Activity logs in the bucket.
