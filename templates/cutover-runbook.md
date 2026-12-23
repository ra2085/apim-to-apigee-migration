# Wave Cutover Runbook: Wave `<N>`

- **Date / Window:** YYYY-MM-DD HH:MM UTC
- **Incident Commander:** `<name>`
- **Platform / NetOps / App On-Call:** `<names>`
- **APIs in Wave:** `<list>`
- **Cutover Pattern:** Existing L7 edge router | Cloud XLB strangler | APIM strangler | Split hostname
- **Rollback Trigger Thresholds:** 5xx rate `> <X>%`, p95 latency `> <Y> ms`, auth failure spike `> <Z>%`, `TooBigBody` / timeout spike

## T-48h to T-24h: Pre-Flight

- [ ] `apim2apigee validate --dir out/proxies --org <org> --strict` exits `0`.
- [ ] Environment `debugmask` includes `Ocp-Apim-Subscription-Key`, `Authorization`, `subscription-key`, and any custom key headers/query params.
- [ ] Every API Product explicitly sets `environments`.
- [ ] `Quota` policies key on custom app attribute `apim_subscription_id` (not `client_id` or `developer.app.id`).
- [ ] Cloud LB `timeoutSec` > Apigee `io.timeout.millis`.
- [ ] External LB URL map allowlists external hostnames only (spoofed internal `Host` headers rejected/redirected).
- [ ] Take an APIM Backup snapshot (30-day rollback point; note it excludes custom certs/VNet/MI/analytics/portal).
- [ ] If using `--key-mode=preserve`, org-admin audit-log checklist completed and custom sink exclusions applied.
- [ ] Isolated operator ran `secrets-sync --dry-run` and verified counts (zero plaintext secrets in logs or Git).
- [ ] Echo-backend contract tests, fault-path parity matrix, and idempotent `GET`/`HEAD`-only staging replay passed.

## T-2h: Freeze & Secret Sync

- [ ] Freeze configuration changes in Azure APIM for APIs in this wave.
- [ ] Confirm shared resources (KVMs, `TargetServer`s, Shared Flows, Flow Hooks, API Products) are versioned for this release.
- [ ] Deploy exact tested proxy revisions to target Apigee environment.
- [ ] Isolated operator executes `secrets-sync --execute` (outside any LLM session) and records only opaque JSON counts.
- [ ] Run synthetic smoke calls against Apigee X hostnames (verify auth, `OPTIONS` CORS preflight, and error paths).

## T-0: Progressive Traffic Shift

| Step | Target Weight (Apigee X) | Minimum Soak | Owner | Verified By |
| :--- | :---: | :---: | :--- | :--- |
| 1 | 5% | `<duration>` | | |
| 2 | 25% | `<duration>` | | |
| 3 | 50% | `<duration>` | | |
| 4 | 100% | `<duration>` | | |

Monitor at each step: 5xx rate, 401/403/429 rate, p95/p99 latency, target timeouts, `protocol.http.TooBigBody`, and backend error logs.

## Rollback Procedure

1. Shift L7 router weight back to `0%` Apigee X / `100%` Azure APIM.
2. Confirm error rate and latency return to baseline in Azure Monitor.
3. Preserve Apigee Debug/Trace logs and Cloud Monitoring snapshots for root-cause analysis.
4. **Do not assume proxy-revision rollback reverts shared state:** KVMs, `TargetServer`s, Shared Flows, Flow Hooks, API Products, and deleted keys must be restored separately using versioned release configs.
5. Do not delete Apigee apps, keys, or the Azure APIM service until the post-cutover soak completes.

## Post-Cutover (T+24h to T+7d)

- [ ] Update `migration-status` attribute to `migrated` in Apigee API hub.
- [ ] Update developer portal documentation and send key-rotation notice if running dual-key `preserve` mode.
- [ ] Move ongoing API ownership into the Day-2 GitOps repository (copied from `examples/target-repo/`).
- [ ] Delete temporary JIT migration identities once all waves complete.
- [ ] Decommission Azure APIM APIs and temporary cross-cloud egress paths after the soak period.
