---
hide:
  - navigation
---

# AI-Assisted Quickstart

Use your preferred AI coding assistant in Google Cloud Shell or a local terminal to plan and run an Azure APIM to Apigee X migration in plain language. Your assistant pairs the `apim2apigee` CLI and Terraform starters with four portable migration skills included in this repository.

## How the CLI and Agent Skills Work Together

The repository separates predictable automation from guided design work:

- **Deterministic CLI and Terraform starters:** `apim2apigee` exports read-only APIM metadata, strips secrets, computes complexity tiers, previews and runs API hub sync, generates ready-to-deploy proxy bundles, validates output, and transfers secrets inside an isolated runner. The Terraform starters in [examples/](https://github.com/ra2085/apim-to-apigee-migration/tree/main/examples) cover POC and production Shared VPC foundations.
- **Portable migration skills ([`.agents/skills/`](https://github.com/ra2085/apim-to-apigee-migration/tree/main/.agents/skills)):** Four skills encode the migration questions, guardrails, translation rules, and cutover checks so you do not have to memorize CLI flags or networking edge cases.

| Skill | When to Use It | Main Output |
| :--- | :--- | :--- |
| **`apim-network-tf`** | Designing Apigee X and API hub networking | Adapted Terraform over pinned modules, diagram, and immutability checklist |
| **`apim-assess`** | Scanning APIM and planning waves | Complexity report, API hub dry-run, 4-wave plan, and decision record |
| **`apim-translate`** | Completing generated proxy `TODO` items | Updated proxy bundles, shared flows, and `apim2apigee validate` results |
| **`apim-cutover`** | Preparing deployment and Day-2 handoff | Readiness check, isolated `secrets-sync` commands, runbook, and notice |

## 1. Open the Repository

Launch Google Cloud Shell with this repository cloned, or clone it locally:

[![Open in Cloud Shell](https://gstatic.com/cloudssh/images/open-btn.svg)](https://shell.cloud.google.com/cloudshell/open?cloudshell_git_repo=https://github.com/ra2085/apim-to-apigee-migration&cloudshell_git_branch=main&cloudshell_workspace=.&cloudshell_open_in_editor=README.md)

```bash
git clone https://github.com/ra2085/apim-to-apigee-migration.git
cd apim-to-apigee-migration
```

Building the CLI from source requires Go 1.24 or later. Running Terraform validation requires Terraform 1.12.2 or later.

## 2. Start Your Coding Assistant

The repository includes [AGENTS.md](https://github.com/ra2085/apim-to-apigee-migration/blob/main/AGENTS.md), [CLAUDE.md](https://github.com/ra2085/apim-to-apigee-migration/blob/main/CLAUDE.md), [`.gemini/settings.json`](https://github.com/ra2085/apim-to-apigee-migration/blob/main/.gemini/settings.json), and the four skills under `.agents/skills/`.

=== "Antigravity CLI"

    Antigravity CLI (`agy`) reads `AGENTS.md` and `.agents/skills/` automatically.

    ```bash
    cd apim-to-apigee-migration
    agy
    ```

    Example prompt:

    ```text
    Run the offline migration workflow against fixtures/01-standard-rest, summarize any
    warnings and metering impact from the report, generate the Apigee proxy bundles, and
    validate them locally.
    ```

=== "Gemini CLI"

    `.gemini/settings.json` configures Gemini CLI (`gemini`) to load `AGENTS.md` (there is no separate `GEMINI.md` file in this repository).

    ```bash
    cd apim-to-apigee-migration
    gemini
    ```

    Example prompt:

    ```text
    I want to design Apigee X and API hub networking for a production Shared VPC migration.
    Ask me the networking questions one group at a time, then generate the Terraform and a
    traffic diagram without running terraform apply.
    ```

=== "Claude Code"

    `CLAUDE.md` imports `AGENTS.md`. Copy the skills into `.claude/skills/` locally before starting (`.claude/` is gitignored so local copies are not committed):

    ```bash
    cd apim-to-apigee-migration
    mkdir -p .claude/skills
    cp -R .agents/skills/* .claude/skills/
    claude
    ```

    Example prompt:

    ```text
    Inspect the assessment in out/report/assessment.json, pick the first Tier 2 API,
    resolve its scaffolded TODO items in out/proxies while keeping Wave 1 compatibility,
    and run apim2apigee validate offline.
    ```

=== "Cursor"

    Open the cloned `apim-to-apigee-migration` folder in Cursor. Cursor discovers `AGENTS.md` automatically (this repository stores skills in `.agents/skills/`, not `.agents/rules/`).

    Paste any prompt below into Chat or Composer, and mention `.agents/skills/<skill-name>/SKILL.md` if you want to pin a specific workflow.

=== "Codex"

    Codex reads `AGENTS.md` automatically.

    ```bash
    cd apim-to-apigee-migration
    codex
    ```

    Example prompt:

    ```text
    Review out/proxies for cutover readiness, run the offline strict validation check, and
    draft the cutover runbook plus the isolated-runner commands a human operator should run
    for secrets-sync in preserve mode.
    ```

## 3. Sample Prompts by Migration Goal

Adapt these prompts to your own environment. Keep all real secrets, IP addresses, CIDRs, project IDs, and tenant IDs out of the prompt.

=== "Try With Sample Data (No Azure)"

    **Goal:** Walk through the full workflow locally using the bundled synthetic exports before touching an Azure subscription.

    ```text
    Build apim2apigee and run extract and assess against both fixtures/01-standard-rest
    and fixtures/02-complex-enterprise. Compare the two reports in plain language:
    1. Group the APIs by complexity tier and explain why any API landed in Tier 3 or 4.
    2. List only the warnings actually triggered (such as path collisions, metering
       impact, or invalid key formats).
    3. Propose a 4-wave migration order for the complex fixture.
    ```

=== "Network & Terraform (Q&A)"

    **Goal:** Design an Apigee X and API hub layout by answering guided questions.

    ```text
    Help me provision Apigee X and Apigee API hub for our migration using apim-network-tf.
    We have both external and internal callers, private backends in GCP and Azure, and an
    existing Shared VPC. Ask me any remaining questions with defaults, generate the
    Terraform files and a diagram of active traffic directions, list irreversible settings,
    and run terraform fmt and validate without running terraform apply.
    ```

=== "Network From a Snapshot"

    **Goal:** Pass a sanitized [`network-snapshot.yaml`](https://github.com/ra2085/apim-to-apigee-migration/blob/main/.agents/skills/apim-network-tf/references/network-snapshot.example.yaml) containing only booleans, enums, counts, and region names.

    ```text
    Here is our sanitized network snapshot (no real IPs, CIDRs, project IDs, or hostnames):
    ./my-network-snapshot.yaml

    Use apim-network-tf to generate the recommended Terraform over the pinned
    cloud-foundation-fabric examples, explain any hard-stop constraints (such as VPC-SC,
    Shared VPC ordering, or timeouts), ask follow-up questions only for fields marked
    unknown, and stop after validation.
    ```

=== "Assess & Plan Waves"

    **Goal:** Scan an offline `Azure/apiops` export (or live read-only APIM), preview API hub registration, and draft a decision record.

    ```text
    Run extract and assess against our offline APIOps export at ./apim-export for service
    my-apim. Confirm secrets were redacted, preview an API hub sync with --dry-run (note
    whether we should use --enrich-only if the built-in Azure APIM plugin is already
    enabled), recommend a tenancy model for 15 business units, and draft the ADR using
    templates/adr-migration-decisions.md.
    ```

=== "Translate Complex Policies"

    **Goal:** Turn scaffolded `TODO` markers and complex APIM policies into validated Apigee proxy bundles one API at a time.

    ```text
    Read out/report/assessment.json and translate the remaining TODO items for the
    orders-api proxy in out/proxies using apim-translate:
    1. Keep the API contract compatible with Azure APIM (Wave 1).
    2. Use built-in Apigee policies before falling back to JavaScript.
    3. Keep credentials referenced through masked KVM variables (never hardcoded).
    4. Run apim2apigee validate --dir out/proxies --offline and fix any errors.
    ```

=== "Cutover & Day-2 Handoff"

    **Goal:** Prepare operator commands, a wave runbook, a key-rotation notice, and the permanent Day-2 repo handoff.

    ```text
    Prepare Wave 1 cutover for orders-api using apim-cutover:
    1. Check readiness against the pre-cutover gate and run apim2apigee validate with
       --strict offline.
    2. Print the audit-log pre-flight command and the exact dry-run and execute commands
       for a human operator to run secrets-sync in preserve mode inside an isolated runner
       (do not run secrets-sync --execute).
    3. Draft a cutover runbook using templates/cutover-runbook.md (5%, 25%, 50%, 100%
       weighted shift behind Azure Front Door) and a key-rotation notice using
       templates/key-rotation-comms.md.
    4. Summarize how to move the validated proxy into examples/target-repo/.
    ```

## 4. Safety Boundaries for AI Sessions

The instructions in [AGENTS.md](https://github.com/ra2085/apim-to-apigee-migration/blob/main/AGENTS.md) block assistants from performing high-risk or secret-handling actions directly:

- **No secrets or real user data:** Never paste `.env` files, private keys, subscription keys, or real developer emails into a prompt. The assistant treats `out/inv/` as read-only and untrusted input.
- **No raw network identifiers:** Replace private IP addresses, CIDR ranges, project IDs, subscription/tenant IDs, and internal hostnames with placeholders before sharing network details.
- **No `secrets-sync --execute`:** The assistant prints the pre-flight and isolated-runner commands for a human operator to run outside the AI session.
- **No `terraform apply`:** The assistant stops after formatting and validation and hands you an immutability checklist to review before applying.

## 5. Bring Apigee Skills Into Your Day-2 Repo

Once cutover finishes and you move into your permanent API repository (based on [examples/target-repo/](https://github.com/ra2085/apim-to-apigee-migration/tree/main/examples/target-repo)), retire the four migration skills and install the pinned upstream skills from `GoogleCloudPlatform/apigee-samples`:

```bash
git clone --filter=blob:none --no-checkout \
  https://github.com/GoogleCloudPlatform/apigee-samples.git /tmp/apigee-samples
git -C /tmp/apigee-samples sparse-checkout set apigee-agent-skills/skills
git -C /tmp/apigee-samples checkout fb5842fdb998b494d8b705a592009c2f2a390a8d
mkdir -p /path/to/your-api-repo/.agents/skills
cp -R /tmp/apigee-samples/apigee-agent-skills/skills/* /path/to/your-api-repo/.agents/skills/
rm -rf /tmp/apigee-samples
```

The recommended skills for ongoing maintenance are `apigee-deploy-and-ops`, `apigee-security-engineering`, `apigee-performance-engineering`, `apigee-proxy-review`, and `apigee-apihub-integration` (plus `apigee-ai-gateway` for LLM/MCP proxies and `apigee-aft-authoring` for net-new simple APIs). See [Day-2 Operations](day2-operations.md) for the full target workflow.
