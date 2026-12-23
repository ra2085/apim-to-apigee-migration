# Customer / Consumer Key-Rotation Communication Templates

Choose the template matching the `--key-mode` used for the wave. Never include raw API keys or client secrets in email, chat, or tickets.

---

## Template A: Dual-Key Migration (`--key-mode=preserve`, Zero Upfront Change)

**Subject:** Action optional before `<RETIRE_DATE>`: `<API_NAME>` migrated to Apigee; new API key available

Hello `<CONSUMER_NAME_OR_TEAM>`,

On `<CUTOVER_DATE>`, `<API_NAME>` moved to our new API gateway on Apigee X.

- **No immediate change is required.** Your existing subscription key continues to work with the same request endpoint and header (`<HEADER_NAME>`, e.g., `Ocp-Apim-Subscription-Key`).
- **New key available for rotation:** A fresh key has been provisioned alongside your existing key under your application in `<PORTAL_OR_VAULT_URL>`.
- **Recommended action:** Update your client configuration to use the new key and verify traffic before `<RETIRE_DATE>`.
- **Retirement date:** On `<RETIRE_DATE>`, the legacy key will be revoked and removed.

If you see unexpected `401`, `403`, or `429` responses, contact `<SUPPORT_CHANNEL>` with the request timestamp and correlation ID (do not send your API key).

---

## Template B: Pre-Cutover Rotation (`--key-mode=rotate-pre` or Invalid-Char / Master Keys)

**Subject:** Action required before `<CUTOVER_DATE>`: rotate API key for `<API_NAME>`

Hello `<CONSUMER_NAME_OR_TEAM>`,

We are migrating `<API_NAME>` to Apigee X on `<CUTOVER_DATE>`. As part of this migration, your existing API key cannot be carried forward and must be replaced before cutover.

1. Retrieve your new API key from `<PORTAL_OR_VAULT_URL>` (available starting `<KEY_AVAILABLE_DATE>`).
2. Test against `<STAGING_OR_NEW_ENDPOINT>` using header `<HEADER_NAME>`.
3. Deploy the new key to your client before `<CUTOVER_DATE>`.
4. Legacy keys will stop working when traffic completes cutover on `<CUTOVER_DATE>`.

Reach out to `<SUPPORT_CHANNEL>` if you need an extension or help testing. Do not paste API keys in tickets or email.

---

## Template C: Final Legacy-Key Retirement Reminder (T-7 Days)

**Subject:** Reminder: legacy API key for `<API_NAME>` retires on `<RETIRE_DATE>`

Hello `<CONSUMER_NAME_OR_TEAM>`,

Our records show your application is still sending requests using the legacy migrated key for `<API_NAME>`. Please switch to the replacement key in `<PORTAL_OR_VAULT_URL>` before `<RETIRE_DATE>`, when the legacy key will be revoked.

Contact `<SUPPORT_CHANNEL>` if you need assistance confirming traffic on the new key.
