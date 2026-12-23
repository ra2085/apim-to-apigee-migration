# Security, Secret Separation & Subscription Keys

## Two-Step Secret Separation

1. **Metadata export (`extract`, Phase 1A):** Read-only metadata identity (no `:listSecrets` or `:listValue`). Runs structural AST redaction over sensitive policy attributes/elements (`authentication-basic`, `Authorization`, `*key*`, `*secret*`, `*token*`, `*password*`, `*sas*`, `*sig*`, `cookie`, JWT signing keys, backend credentials) plus a residual regex guard, strips OpenAPI JSON `example`/`examples`, and omits user emails/names. Pair with external `gitleaks` in CI.
2. **Direct secret transfer (`secrets-sync`):** Runs in an isolated ephemeral runner with short-lived OIDC/WIF credentials (zero static keys, zero Git access, zero LLM access, zero plaintext disk writes, zero CLI flag credentials). Streams secret named values, developers, and subscription keys directly over HTTPS into Apigee REST. (Key Vault-backed secrets and certificate/keystore sync are deferred to Phase 2.)

## Four Isolated, Time-Bounded (JIT) Identities

- **Azure Metadata Reader:** Custom role with `Microsoft.ApiManagement/service/read` and `service/*/read` only (no `*/listSecrets/action`, `*/listValue/action`, or `users/keys/read`).
- **Azure Secrets Reader (JIT):** Custom role with only required `listSecrets`/`listValue` actions (including workspace variants) plus `Key Vault Secrets User` on targeted vaults; no write/delete.
- **GCP Config Writer:** Proxies, shared flows, deployments, `apiproducts`, `targetservers`, `appgroups`, `keystores.create`, `references`, `maskconfigs`, `secretmanager.secrets.create` (shell only).
- **GCP Secrets Writer (JIT, write-only):** `developers.{create,get,update}`, `developerapps.{create,get}`, `appkeys.{create,manage,delete}`, `keyvaluemaps.{create,get}`, `keyvaluemapentries.{create,update}`, `keystorealiases.create`, `roles/secretmanager.secretVersionAdder`. Withhold `keyvaluemapentries.{get,list}`, `keyvaluemaps.{update,delete}`, and `secretmanager.versions.access`. Add an IAM Deny Policy blocking `apigee.keyvaluemaps.update` except break-glass.

## Impossible to Export from Azure APIM

Re-issue, rebuild, or re-consent the following (they cannot be exported):

- Private keys of directly uploaded PFX certificates (client/backend and custom-domain `Custom` certs).
- Private keys of APIM `Managed` TLS certificates (replace with Google-managed certs using Certificate Manager DNS authorization).
- Key Vault-backed certificates with `exportable: false`.
- APIM built-in developer portal user passwords and password hashes.
- Credential Manager (`authorizations`) stored OAuth 2.0 access/refresh tokens and end-user consents.
- APIM Backup/Restore blobs (opaque, 30-day TTL, restorable only to APIM).

## Subscription Keys & Cloud Audit Logs

Apigee key-management write APIs (`POST .../keys` and `POST .../keys/{key}` for create, product binding, revoke, update, **and delete**) generate **Admin Activity** audit logs (`cloudaudit.googleapis.com/activity`) containing the target resource path (`keys/{key}`) and audited request/response fields. See [Apigee audit logging](https://cloud.google.com/apigee/docs/api-platform/debug/audit-logging), [Importing existing keys](https://cloud.google.com/apigee/docs/api-platform/publish/import-existing-consumer-keys-and-secrets), and [Cloud Logging routing](https://cloud.google.com/logging/docs/routing/overview).

- Admin Activity logs always route to the originating project's `_Required` bucket for **400 days** and cannot be disabled, shortened, deleted, or excluded (even by intercepting org/folder sinks). They are readable by `roles/viewer`, `roles/editor`, `roles/owner`, and `roles/logging.viewer`.
- `_Default` and custom org/folder/project sinks (SIEM, BigQuery, GCS) **can** add exclusion filters on `protoPayload.methodName` to avoid exporting keys downstream.
- Field-Level ACLs (`logging.fields.access`) can restrict `protoPayload` leaf fields, but are incompatible with Log Analytics, ignored by linked BigQuery datasets, and hide `resourceName` across all Admin Activity logs in the bucket.

### Org-Admin Pre-Flight Checklist (Run Before Importing Live Keys)

```bash
# Inspect custom sinks on the project, parent folder, and organization
gcloud logging sinks list --project=YOUR_APIGEE_PROJECT
gcloud logging sinks list --organization=YOUR_ORG_ID

# Inspect principals holding viewer / logging.viewer roles on the Apigee project
gcloud projects get-iam-policy YOUR_APIGEE_PROJECT \
  --flatten="bindings[].members" \
  --filter="bindings.role:(roles/viewer OR roles/editor OR roles/owner OR roles/logging.viewer)" \
  --format="table(bindings.role,bindings.members)"
```

### Key-Migration Modes

| Mode | Upfront Client Change | Raw `K` in `_Required` (400d) | Extra Proxy Complexity | Target Use |
| :--- | :--- | :--- | :--- | :--- |
| **`preserve`** *(keeps `K_new` for optional dual-key rotation; optional `--single-key`; requires `--ack-audit-log-exposure`)* | None | Yes (create, bind, delete) | None | POC (synthetic/test keys only) and prod where upfront client changes are rejected (retire `K` on your schedule so the 400-day log only holds dead keys). |
| **`rotate-pre`** | Required | No | None | Preferred when upfront client change is feasible; **mandatory** for `master`, leaked, and colliding keys. |
| **`preserve-hashed`** *(Phase 2 reference pattern)* | None | No (only `h1_<64-hex>`) | High | Opt-in SharedFlow for regulated orgs banning raw keys in logs. Stores `h1_<64-hex>` via `hmacSha256(private.pepper,private.raw_key,'utf-8','hex')` with a `key_format=hmac-sha256-v1` replay guard so reading the hash from logs cannot authenticate as a raw key. Back up `pepper` in Secret Manager. |

### Special-Case Keys & Runtime Secrets

- Allowed syntax: `^[A-Za-z0-9_-]{1,2048}$`, org-wide unique, max **10 keys/app**. Map **1 APIM subscription = 1 Apigee App** and key `Quota` on an immutable custom app attribute (`apim_subscription_id`), not `client_id` (avoids 2x to 3x quota) and not `developer.app.id`.
- Newly created keys always start `approved`. For `suspended` subscriptions, revoke via `POST .../keys/{key}?action=revoke` with `Content-Type: application/octet-stream` and an empty body **before** attaching API Products.
- KVM `maskedValues` defaults to `false` and is reversible; any proxy in a shared environment can read any env/org KVM at runtime. Use **proxy-scoped** KVMs for single-API secrets (inherits Space IAM) and dedicated environments for isolated shared secrets.
- Configure environment `debugmask` for `Ocp-Apim-Subscription-Key`, `Authorization`, `subscription-key`, and any custom key header/query param before routing traffic.
