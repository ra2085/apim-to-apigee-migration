# Security and Subscription Keys

**Can you keep your existing Azure APIM subscription keys?** Yes. You can either keep existing keys so clients do not change during cutover, or issue replacement keys upfront to keep old raw keys out of Cloud Audit Logs.

## Key-Migration Modes

| Mode | Client Change | Raw Key in Audit Logs (400 Days) | Extra Proxy Work | Best Fit |
| :--- | :--- | :--- | :--- | :--- |
| **`preserve`** | None | Yes (all key writes) | None | POCs (test keys) or migrations where clients cannot change upfront. |
| **`rotate-pre`** | Required | No | None | Teams that can update clients early; required for `master`, leaked, or colliding keys. |

- **`preserve` mode** creates each existing key alongside a new backup key (`K_new`) so you can retire old keys on your own schedule. Pass `--single-key` if you do not want the backup key. It requires `--ack-audit-log-exposure` after completing the pre-flight check below.
- **Hashed-key option (planned):** A future opt-in shared flow pattern will store salted HMAC-SHA256 hashes instead of raw keys for regulated teams that prohibit raw keys in audit logs and cannot update clients upfront. This is not yet included in the CLI.

### Audit-Log Check Before Importing Live Keys

When Apigee creates, updates, binds, revokes, or deletes a consumer key, it writes a Cloud Audit Log entry (`cloudaudit.googleapis.com/activity`) that includes the key in the resource path (`keys/{key}`).

- These Admin Activity logs go to the project's `_Required` bucket for **400 days**. They cannot be disabled, shortened, deleted, or excluded.
- Anyone with `roles/viewer`, `roles/editor`, `roles/owner`, or `roles/logging.viewer` on the Apigee project can read them.
- You **can** exclude those events from `_Default` and custom sinks (SIEM, BigQuery, Cloud Storage) by filtering on `protoPayload.methodName`.

See [Apigee audit logging](https://cloud.google.com/apigee/docs/api-platform/debug/audit-logging), [Importing existing keys](https://cloud.google.com/apigee/docs/api-platform/publish/import-existing-consumer-keys-and-secrets), and [Cloud Logging routing](https://cloud.google.com/logging/docs/routing/overview) for details.

Run this check before calling `secrets-sync --execute` with `--key-mode preserve`:

```bash
# Check where logs are exported at the project and organization levels
gcloud logging sinks list --project=YOUR_APIGEE_PROJECT
gcloud logging sinks list --organization=YOUR_ORG_ID

# Check who can read Admin Activity logs on the Apigee project
gcloud projects get-iam-policy YOUR_APIGEE_PROJECT \
  --flatten="bindings[].members" \
  --filter="bindings.role:(roles/viewer OR roles/editor OR roles/owner OR roles/logging.viewer)" \
  --format="table(bindings.role,bindings.members)"
```

## Two-Step Secret Separation

Migration keeps configuration and secrets on separate paths so credentials never enter Git repositories, assessment reports, or AI prompts.

1. **Metadata export (`extract`):** Uses a read-only identity with no secret-read permissions. It removes sensitive headers, query parameters, passwords, tokens, keys, OpenAPI JSON examples, and developer emails/names before saving. Run `gitleaks` in CI as a second guard.
2. **Direct secret transfer (`secrets-sync`):** Runs in an isolated, ephemeral runner with short-lived OIDC/WIF credentials and no Git or AI access. It streams secret named values, developers, and subscription keys directly over HTTPS from Azure to Apigee without writing plaintext values to disk.

*Current scope:* Azure Key Vault-backed secrets and certificate/keystore sync are not yet implemented in `secrets-sync` (planned for a later release).

## Four Isolated Roles

Use separate, short-lived identities for reading metadata, writing config, reading secrets, and writing secrets:

| Role | Access |
| :--- | :--- |
| **Azure Metadata Reader** | `Microsoft.ApiManagement/service/read` and `service/*/read` only (no `listSecrets` or `listValue`). |
| **Azure Secrets Reader (JIT)** | Only required `listSecrets` and `listValue` actions (plus `Key Vault Secrets User` when needed). No write or delete. |
| **GCP Config Writer** | Proxies, shared flows, deployments, API products, target servers, app groups, empty keystores, references, debug masks, and empty Secret Manager shells. |
| **GCP Secrets Writer (JIT, write-only)** | Create/update developers, apps, keys, KVM entries, keystore aliases, and Secret Manager versions. Withhold entry-read and KVM-update/delete permissions; block `apigee.keyvaluemaps.update` with an IAM Deny Policy except break-glass. |

## Items Azure APIM Cannot Export

Azure APIM does not allow exporting the following items, so plan to re-issue or recreate them in Apigee:

- Private keys of uploaded PFX certificates (backend, client, and custom-domain certificates).
- Private keys of APIM-managed TLS certificates (replace with Google-managed certificates using Certificate Manager DNS authorization).
- Key Vault-backed certificates marked `exportable: false`.
- Built-in developer portal user passwords and password hashes.
- Credential Manager OAuth 2.0 tokens and end-user consents.
- APIM backup/restore blobs (opaque format, 30-day TTL, restorable only to APIM).

## Special-Case Keys and Runtime Secrets

<a id="special-case-keys"></a>

- **Key format and mapping:** Keys must match `^[A-Za-z0-9_-]{1,2048}$`, be unique across the Apigee org, and stay within 10 keys per app. Map one APIM subscription to one Apigee App, and key `Quota` on an immutable `apim_subscription_id` attribute so dual keys do not double a caller's quota.
- **Suspended subscriptions:** New Apigee keys start `approved`. `secrets-sync` revokes suspended keys (`POST .../keys/{key}?action=revoke` with `Content-Type: application/octet-stream` and an empty body) before attaching API Products.
- **Masked KVMs:** Apigee KVM `maskedValues` defaults to `false`, and any proxy in a shared environment can read environment-scoped KVMs. Use proxy-scoped KVMs for single-API secrets, or dedicated environments when teams need isolated shared secrets.
- **Debug masking:** Configure environment `debugmask` rules for `Ocp-Apim-Subscription-Key`, `Authorization`, `subscription-key`, and any custom key header or query parameter before routing live traffic.
