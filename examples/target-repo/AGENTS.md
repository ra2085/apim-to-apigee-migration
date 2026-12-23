# Agent Instructions (Apigee Day-2 API Repository)

This repository manages Apigee X proxies, shared flows, environment configuration (no secret values), and OpenAPI specifications using standard Apigee tooling.

## Pinned Upstream Skills

Install these skills directly from `GoogleCloudPlatform/apigee-samples` pinned to commit `fb5842fdb998b494d8b705a592009c2f2a390a8d` under `apigee-agent-skills/skills/`:

- `apigee-deploy-and-ops` (deployment, rollback, revision pruning, observability)
- `apigee-security-engineering` (note: enforce external IP allowlists in Cloud Armor rather than `AccessControl` behind Cloud LB)
- `apigee-performance-engineering` (note: use `hmacSha256(key,valueToSign[,keyencoding[,outputencoding]])`; verify `MessageTemplate` names against official Apigee docs)
- `apigee-proxy-review` (pre-PR review)
- `apigee-apihub-integration` (API hub catalog updates)
- Optional: `apigee-ai-gateway` (LLM/MCP proxies) and `apigee-aft-authoring` (net-new simple REST/AI APIs)

## Rules

1. Never commit plaintext secrets, `.env*`, `*.pem`, `*.pfx`, `*.key`, or compiled `.jar` files.
2. Always set `environments` explicitly on API Product definitions.
3. Key `Quota` policies on the immutable custom app attribute `apim_subscription_id` rather than `client_id`.
4. Keep migrated proxies in Native Apigee XML under `proxies/<api>/apiproxy/`. Do not run `terraform apply` from this repository.
5. Validate every proxy with `gcloud apigee apis` / `apigeecli` and update `specs/` before requesting review.
