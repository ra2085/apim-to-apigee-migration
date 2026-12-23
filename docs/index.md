---
hide:
  - navigation
---

# <img src="img/Apigee-512-color.png" alt="Apigee Logo" width="40" style="vertical-align: middle; margin-right: 8px;" /> Azure APIM to Apigee X

A practical migration toolkit, Terraform starter set, and agent skills pack for moving APIs from Azure API Management (APIM) to Apigee X. Keep existing clients working, track every API in Apigee API hub from day one, and leave the migration tool behind once cutover finishes.

<div class="apigee-hero-actions">
  <a class="apigee-btn-primary" href="quickstart/">Get Started</a>
  <a class="apigee-btn-secondary" href="ai-quickstart/">AI-Assisted Quickstart</a>
  <a class="apigee-btn-secondary" href="https://github.com/ra2085/apim-to-apigee-migration">View on GitHub</a>
</div>

---

## Why Teams Use This Approach

<div class="grid cards" markdown>

-   **Keep Existing Clients Working**

    ---

    Choose between keeping existing APIM subscription keys or issuing replacement keys ahead of cutover. Move secrets directly from Azure to Apigee without touching Git or AI prompts.

-   **One Catalog From Day One**

    ---

    Core Apigee API hub is free. Register APIM APIs before moving traffic so teams share one view of specs, owners, and migration wave status across both gateways.

-   **Predict Effort Before Moving**

    ---

    Scan a read-only APIM export to see which policies translate automatically, which need review, and how your choices affect Apigee metering and limits.

-   **No Lock-In After Cutover**

    ---

    Retire `apim2apigee` when migration ends. Your ongoing repository runs on standard Apigee tooling (`gcloud` and `apigeecli`) with GitHub Actions or Azure DevOps templates.

</div>

---

## The 4-Step Migration Path

```mermaid
flowchart LR
    A[1. Provision<br/>Apigee X + API hub] --> B[2. Inventory<br/>Read-only export + catalog]
    B --> C[3. Assess & Build<br/>Report + proxy bundles]
    C --> D[4. Cut Over<br/>Keys, traffic & Day-2 repo]
```

| Step | What Happens | Where to Start |
| :--- | :--- | :--- |
| **1. Provision** | Deploy Apigee X (Private Service Connect by default) and API hub for a POC or Shared VPC. | [Networking, Cutover & Tenancy](networking-and-tenancy.md) |
| **2. Inventory** | Export read-only APIM config with secrets scrubbed, then sync APIs into API hub. | [Quickstart](quickstart.md) |
| **3. Assess & Build** | Review complexity tiers and warnings, generate proxy bundles, and refine complex policies. | [Policy Coverage & Waves](policy-matrix.md) |
| **4. Cut Over** | Transfer secrets in an isolated runner, shift traffic gradually, and move to your Day-2 repo. | [Security & Keys](security-and-keys.md) and [Day-2 Operations](day2-operations.md) |

---

## Choose Your Starting Point

- **Running a POC?** Start with the [Quickstart](quickstart.md) to test against the bundled sample exports, then use the [POC Quickstart Terraform example](https://github.com/ra2085/apim-to-apigee-migration/tree/main/examples/poc-quickstart).
- **Planning a production network?** Review [Networking, Cutover, and Tenancy](networking-and-tenancy.md) and the 3-step [Production Shared VPC example](https://github.com/ra2085/apim-to-apigee-migration/tree/main/examples/prod-shared-vpc).
- **Reviewing security and keys?** Read [Security and Subscription Keys](security-and-keys.md) before importing any live consumer key.
- **Preparing your team for Day 2?** Inspect [Day-2 Operations](day2-operations.md), the [starter target repo](https://github.com/ra2085/apim-to-apigee-migration/tree/main/examples/target-repo), and the [planning templates](https://github.com/ra2085/apim-to-apigee-migration/tree/main/templates).
- **Using an AI coding assistant?** Follow the [AI-Assisted Quickstart](ai-quickstart.md) for setup steps and copy-pasteable prompts covering all four skills in `.agents/skills/`.

---

!!! note "Repository Status"
    This is an experimental personal repository under `ra2085` (Apache 2.0), not an official Google product, with no SLA or support commitment. It is tested with unit tests, offline sample exports, and `terraform validate`, and has **not yet been validated against a live Azure APIM tenant**. See [Technical Details](reference/technical-details.md) and the [Live Calibration Checklist](reference/live-calibration-checklist.md) for current verification scope.
