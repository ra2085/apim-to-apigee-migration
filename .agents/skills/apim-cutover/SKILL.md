---
name: apim-cutover
description: Prepares Apigee X pre-cutover verification, isolated secrets-sync operator commands, progressive single-hostname traffic shifting, rollback steps, key-rotation communications, and Day-2 handoff to the target GitOps repository. Use when preparing to deploy, transfer secrets, cut over traffic, or retire apim2apigee.
---

# Cutover Planning, Verification & Day-2 Handoff

Prepare safe, auditable cutover artifacts and guide handoff to standard Apigee tooling.

## Non-Negotiable Isolation Rule

- **Never run `apim2apigee secrets-sync --execute` from an AI agent session.** Always hand the exact operator command to a human running inside an ephemeral, isolated runner (zero Git checkout, zero LLM access, zero plaintext disk writes, short-lived OIDC/WIF tokens only).
- You **may** run `apim2apigee secrets-sync --print-preflight --org <org>` (prints the public `gcloud` checklist only) and `apim2apigee validate` / `apim2apigee scaffold`.

## Step 1: Pre-Cutover Readiness Gate

Confirm all items before shifting live traffic:

1. **Validation:** `apim2apigee validate --dir out/proxies --org <org> --strict` exits `0` (zero `TODO(apim2apigee)` markers, zero unresolved `{{...}}` placeholders, zero blocking security findings).
2. **DebugMask:** Environment `debugmask` is configured for `Ocp-Apim-Subscription-Key`, `Authorization`, `subscription-key`, and any custom key header/query parameter.
3. **API Products:** Every API Product explicitly sets `environments` (empty grants all environments).
4. **Timeout chain:** Cloud LB `timeoutSec` (default 30s; raise to e.g. `75s`) > Apigee `io.timeout.millis` (default 55s vs. APIM 300s) and `ServiceCallout` (55s).
5. **Quota bucketing:** Verify `Quota` policies key on the immutable custom app attribute `apim_subscription_id` (not `client_id`, which multiplies quota by key count, and not `developer.app.id`).
6. **mTLS (if enabled):** Confirm self-signed client certs are replaced (Cloud LB mTLS rejects them), Direct PSC (L4) is blocked on mTLS envs, and every Backend Service sets client-cert headers.

## Step 2: Generate Operator Instructions for `secrets-sync`

Print the org-admin audit-log checklist first when using `--key-mode=preserve`:

```bash
apim2apigee secrets-sync --print-preflight --org <apigee-org>
```

Provide the operator with the isolated runner command (dry-run first, then `--execute`):

```bash
# Dry-run (never calls :listValue or :listSecrets)
apim2apigee secrets-sync \
  --subscription <sub-id> --resource-group <rg> --service <apim-name> \
  --org <apigee-org> --env <apigee-env> \
  --key-mode preserve \
  --product-map product-map.json \
  --dry-run --json

# Execute (human operator in isolated runner only; add --ack-audit-log-exposure after org-admin review)
apim2apigee secrets-sync \
  --subscription <sub-id> --resource-group <rg> --service <apim-name> \
  --org <apigee-org> --env <apigee-env> \
  --key-mode preserve --ack-audit-log-exposure \
  --product-map product-map.json \
  --execute --json
```

- Remind the operator: default `preserve` keeps the newly generated `K_new` alongside the legacy key `K` for later rotation (pass `--single-key` only if intentionally deleting `K_new`). Use `--key-mode rotate-pre` whenever clients can rotate upfront.
- Use **synthetic/test keys** for POCs (never import live production keys into a throwaway org).
- Suspended subscriptions are revoked (`POST .../keys/{key}?action=revoke`, empty `application/octet-stream` body) **before** API Products are bound.
- Key Vault-backed named values are deferred in Phase 1B; migrate them directly into Secret Manager.

## Step 3: Verification Before Traffic Shift

Because Cloud ALB `requestMirrorPolicy` does **not** support PSC, Internet, or Serverless NEGs:

- Run echo-backend contract tests and a fault-path parity matrix (status codes, error headers, CORS preflight `OPTIONS`).
- Run **idempotent `GET`/`HEAD`-only** staging replay comparisons against APIM (never replay mutating `POST`/`PUT`/`DELETE` traffic).
- Run a load and streaming baseline (not on an Eval org).

## Step 4: Single-Hostname Cutover Pattern

DNS alone cannot shift one API at a time on a shared hostname. Choose in order:

1. **Existing L7 edge router** (Azure Front Door, Cloudflare, Akamai, or App Gateway) with path/prefix routing.
2. **Cloud XLB-in-front strangler:** route migrated coarse prefixes to the Apigee PSC NEG and default `/*` to `*.azure-api.net` (avoids double Apigee call billing).
3. **APIM-in-front strangler:** zero Day-1 DNS flip; disable duplicate APIM policies on forwarded APIs.
4. **Split hostname:** when clients can accept a new hostname.

Progress through weighted traffic steps with explicit soak windows (`5% -> 25% -> 50% -> 100%`).

## Step 5: Rollback & Communications

- **Immutable shared resources:** Rolling back a proxy revision does **not** revert KVMs, `TargetServer`s, Shared Flows, Flow Hooks, API Products, or deleted keys. Version shared resources per release and take an APIM Backup snapshot as a 30-day rollback point before deleting anything in Azure.
- Draft the wave runbook using [templates/cutover-runbook.md](../../../templates/cutover-runbook.md) and customer notices using [templates/key-rotation-comms.md](../../../templates/key-rotation-comms.md).

## Step 6: Day-2 Handoff & Retire `apim2apigee`

1. Copy [examples/target-repo/](../../../examples/target-repo/) into the customer's permanent API GitOps repository (GitHub Actions or Azure DevOps).
2. Point the team at pinned upstream `GoogleCloudPlatform/apigee-samples` skills (`apigee-deploy-and-ops`, `apigee-proxy-review`, `apigee-security-engineering`, `apigee-performance-engineering`, `apigee-apihub-integration`).
3. Update each API's `migration-status` attribute in API hub after cutover, retire temporary cross-cloud egress once backends leave Azure, and delete the temporary migration JIT identities.
