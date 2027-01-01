<div align="center">

  <img src="assets/opticdiff-banner.svg" alt="OpticDiff code-reviewer Banner" width="100%" />

  <br />
  <br />

  <h1>code-reviewer</h1>
  <p><strong>The local-first, noise-free AI code review CLI &amp; pre-push hook for GitHub PRs and GitLab MRs.</strong></p>

  <p>
    <a href="https://github.com/OpticDiff/code-reviewer/actions/workflows/ci.yml"><img src="https://github.com/OpticDiff/code-reviewer/actions/workflows/ci.yml/badge.svg" alt="CI" /></a>
    <a href="https://github.com/OpticDiff/code-reviewer/releases"><img src="https://img.shields.io/github/v/release/OpticDiff/code-reviewer?color=blue&label=release" alt="Release" /></a>
    <a href="https://goreportcard.com/report/github.com/OpticDiff/code-reviewer"><img src="https://goreportcard.com/badge/github.com/OpticDiff/code-reviewer" alt="Go Report Card" /></a>
    <a href="LICENSE"><img src="https://img.shields.io/github/license/OpticDiff/code-reviewer" alt="License" /></a>
    <a href="https://github.com/OpticDiff/code-reviewer-action"><img src="https://img.shields.io/badge/action-OpticDiff%2Fcode--reviewer--action-blue?logo=github" alt="GitHub Action" /></a>
    <a href="https://pre-commit.com"><img src="https://img.shields.io/badge/pre--commit-enabled-brightgreen?logo=pre-commit" alt="pre-commit" /></a>
    <a href="https://brew.sh"><img src="https://img.shields.io/badge/homebrew-OpticDiff%2Ftap-orange?logo=homebrew" alt="Homebrew" /></a>
    <a href="https://nixos.org"><img src="https://img.shields.io/badge/nix-flake%20ready-5277C3?logo=nixos" alt="Nix" /></a>
  </p>
</div>

---

<div align="center">
  <img src="assets/terminal-demo.svg" alt="code-reviewer Terminal Demo" width="100%" />
</div>

---

> **Module Path (`v2.0.0`) & History Reset Notice (`v0.31.0`)**: Starting at `v2.0.0`, the Go module path is `github.com/OpticDiff/code-reviewer/v2` (install with `go install github.com/OpticDiff/code-reviewer/v2/cmd/code-reviewer@v2.0.0`). Earlier clean OSS releases started at `v0.31.0`, and retractions for `v0.2.0` through `v0.30.0` remain on the `v0` module track (`v0.32.x`).

## Why code-reviewer?

Most AI code review bots are closed-source SaaS solutions that demand access to your proprietary codebase, transmit code to external third parties, spam pull requests with pedantic nitpicks, and only execute *after* you have already pushed to CI.

`code-reviewer` is designed for **privacy, high signal, and developer flow**:

| Capability | `code-reviewer` | CodeRabbit | GitHub Copilot PR Review | Qodo (PR-Agent) |
|---|:---:|:---:|:---:|:---:|
| **100% Local / Offline (Ollama, vLLM)** | ✅ **Yes** | ❌ No (SaaS only) | ❌ No (SaaS only) | 🟡 Partial (Docker) |
| **Zero Code Sent to 3rd-Party SaaS** | ✅ **Direct to VPC / Local** | ❌ Sent to vendor | ❌ Sent to MS / OpenAI | 🟡 Config dependent |
| **Multi-Model Consensus Filtering** | ✅ **Yes (Gemini + Claude)** | ❌ No | ❌ No | ❌ No |
| **Shift-Left Local CLI (`--diff`)** | ✅ **Built-in** | ❌ Web/PR only | ❌ Web/PR only | 🟡 Python CLI |
| **Git Pre-Push Hook (`hook install`)** | ✅ **Built-in** | ❌ No | ❌ No | ❌ No |
| **Full GitHub & GitLab Parity** | ✅ **Native comments & notes** | 🟡 GitHub-first | ❌ GitHub only | 🟡 Webhooks |
| **Repo-Aware AST Context** | ✅ **Pure-Go Tree-sitter** | 🟡 Vector DB | 🟡 Proprietary | 🟡 Vector / Grep |
| **Content-Addressable Diff Cache** | ✅ **Instant sub-second hit** | 🟡 Server-side | ❌ No | ❌ No |
| **Safe Auto-Approve (9 Guards)** | ✅ **SHA-pinned** | ❌ No | ❌ No | ❌ No |
| **Security Tabs (SARIF 2.1.0 & SAST)** | ✅ **Native** | 🟡 Custom | 🟡 Native | ❌ No |
| **Binary Footprint** | ✅ **Single binary (<30MB)** | N/A (SaaS) | N/A (SaaS) | Heavy Python/Docker |
| **License** | ✅ **Apache 2.0 Open Source** | ❌ Proprietary | ❌ Proprietary | 🟡 Open Core |

---

## How It Works

```mermaid
flowchart LR
    A[Git Diff / PR / MR] --> B[Tree-sitter AST Symbol Extractor]
    B --> C[Unchanged Code Usage Search]
    C --> D{Diff Cache Hit?}
    D -- Hit --> E[Cached Findings]
    D -- Miss --> F[Model Provider Engine]
    subgraph Providers [Supported Providers]
        P1[Ollama / vLLM / Local]
        P2[Vertex AI - Gemini / Claude]
        P3[AWS Bedrock via LiteLLM]
        P4[OpenAI-Compatible Endpoints]
    end
    F --> Providers
    Providers --> G[Multi-Model Consensus Filter]
    E --> H[Consolidated Results]
    G --> H
    H --> I[ANSI Terminal Output]
    H --> J[GitHub PR Inline Comments & Suggestions]
    H --> K[GitLab MR Discussions & Draft Notes]
    H --> L[SARIF 2.1.0 & GitLab SAST Security Tabs]
    H --> M[SHA-Pinned Safe Auto-Approve]
```

---

## Install

```bash
# Homebrew (macOS / Linux)
brew install OpticDiff/tap/code-reviewer

# Nix Flake
nix run github:OpticDiff/code-reviewer
nix profile install github:OpticDiff/code-reviewer

# mise
mise use -g ubi:OpticDiff/code-reviewer

# Go
go install github.com/OpticDiff/code-reviewer/v2/cmd/code-reviewer@v2.0.0

# Docker
docker pull ghcr.io/opticdiff/code-reviewer:latest
docker run --rm ghcr.io/opticdiff/code-reviewer:latest --help

# Pre-built binary from GitHub Releases
# https://github.com/OpticDiff/code-reviewer/releases

# Build from source
git clone https://github.com/OpticDiff/code-reviewer.git
cd code-reviewer && go build -o code-reviewer ./cmd/code-reviewer
```

---

## Quick Start

### 🔧 10-Second Interactive Setup (`code-reviewer init`)

Bootstrap a production-ready `.code-reviewer.yaml` configuration tailored to your repository with a single command:

```bash
# Interactive setup: auto-detects GitHub vs GitLab, prompts for model & focus areas
code-reviewer init

# Non-interactive: generate instantly with sensible defaults
code-reviewer init --yes

# Force overwrite existing configuration
code-reviewer init --force
```

### ⚡ 30-Second Local Test Drive (Zero Cloud Setup with Ollama)

Review your current uncommitted changes against `origin/HEAD` completely offline:

```bash
code-reviewer --diff --api-url http://localhost:11434/v1 --model qwen3:8b
```

### ☁️ With Vertex AI (Gemini, Claude, Mistral)

```bash
export GOOGLE_CLOUD_PROJECT=my-gcp-project
gcloud auth application-default login

# Multi-model consensus: only keep findings that Gemini + Claude agree on
code-reviewer --diff --models gemini-3.8-flash,claude-sonnet-5
```

### 🛡️ Shift-Left: Block Bad Pushes with Git Pre-Push Hook

Install automatic review before code ever leaves your machine:

```bash
code-reviewer hook install

# Now every git push automatically reviews changed files
# If a HIGH/CRITICAL bug is found, push is prevented!
```

### 🛠️ Common Local CLI Recipes

```bash
# Review against a specific git ref (the ref goes last; flags after it are rejected)
code-reviewer --diff HEAD~3

# Review specific files only
code-reviewer --files internal/handler.go,internal/service.go

# Security audit with custom guidelines
code-reviewer --diff --focus security --custom-prompt examples/prompts/security-audit.md

# Explain the diff in plain English
code-reviewer --diff --explain

# Automatically apply suggested fixes directly to your working tree
code-reviewer --diff --fix

# Generate structured PR description / summary from diff
code-reviewer --diff --summarize

# Output SARIF 2.1.0 for security tooling
code-reviewer --diff --sarif results.sarif
```

### GitLab CI

Add to your `.gitlab-ci.yml`:

```yaml
# Quick setup — uses CI_JOB_TOKEN, no PAT needed
code-review:
  stage: review
  image: gcr.io/$PROJECT/code-reviewer:latest
  rules:
    - if: $CI_PIPELINE_SOURCE == "merge_request_event"
  variables:
    GITLAB_TOKEN: $CI_JOB_TOKEN
    REVIEW_COMMENT_MODE: "notes"
    SARIF_OUTPUT: "results.sarif"
  script:
    - code-reviewer --ci --incremental
  allow_failure: true
  artifacts:
    reports:
      sast: results.sarif
    when: always
```

For inline diff-anchored comments, use a [Project Access Token](https://docs.gitlab.com/ee/user/project/settings/project_access_tokens.html) with `api` scope:

```yaml
code-review:
  variables:
    GITLAB_TOKEN: $CODE_REVIEWER_TOKEN    # PAT with api scope
    REVIEW_COMMENT_MODE: "discussions"
  script:
    - code-reviewer --ci
```

```yaml
# With auto-approve on clean reviews
code-review:
  stage: review
  image: gcr.io/$PROJECT/code-reviewer:latest
  rules:
    - if: $CI_PIPELINE_SOURCE == "merge_request_event"
  variables:
    GITLAB_TOKEN: $CODE_REVIEWER_TOKEN  # PAT with api scope (required for approvals)
    REVIEW_COMMENT_MODE: "discussions"
  script:
    - code-reviewer --ci --auto-approve --audit-log review.jsonl
  artifacts:
    paths:
      - review.jsonl
    when: always
```

```yaml
# With native GitLab SAST security report (Free, Premium, and Ultimate)
code-review-sast:
  stage: review
  image: gcr.io/$PROJECT/code-reviewer:latest
  rules:
    - if: $CI_PIPELINE_SOURCE == "merge_request_event"
  variables:
    GITLAB_TOKEN: $CI_JOB_TOKEN
    SAST_OUTPUT: "gl-sast-report.json"
  script:
    - code-reviewer --ci --incremental --sast gl-sast-report.json
  artifacts:
    reports:
      sast: gl-sast-report.json
    when: always
```

See [`.gitlab-ci.example.yml`](.gitlab-ci.example.yml) for the full setup.

### GitHub Actions

Use the composite action directly from [`OpticDiff/code-reviewer@v2.0.0`](action.yml) (or floating major tag `OpticDiff/code-reviewer@v2`, or [`OpticDiff/code-reviewer-action@v1`](https://github.com/OpticDiff/code-reviewer-action)):

The action verifies release artifact provenance with `gh attestation verify`, so caller workflows should grant:

```yaml
permissions:
  contents: read
  attestations: read
  pull-requests: write # required to post PR review comments
```

```yaml
# Self-hosted (Ollama) — zero auth, no cloud
- uses: OpticDiff/code-reviewer@v2.0.0
  with:
    model: qwen3:8b
    api-url: http://ollama:11434/v1
  env:
    GITHUB_TOKEN: ${{ secrets.GITHUB_TOKEN }}
```

```yaml
# Vertex AI with agent verification, auto-approve & incremental review
# Tip: Use a PAT or GitHub App user token in secrets.CODE_REVIEWER_TOKEN so
# GET /user succeeds and dismissed/open review threads are deduplicated across pushes.
- uses: google-github-actions/auth@v2
  with:
    workload_identity_provider: ${{ secrets.WIF_PROVIDER }}
    service_account: ${{ secrets.WIF_SA }}
- uses: OpticDiff/code-reviewer@v2.0.0
  with:
    project-id: ${{ secrets.GCP_PROJECT }}
    incremental: "true"
    agent: "true"
    agent-scope: high_severity_only
    auto-approve: "true"
    audit-log: review.jsonl
  env:
    GITHUB_TOKEN: ${{ secrets.CODE_REVIEWER_TOKEN || secrets.GITHUB_TOKEN }}
```

See [`examples/github/`](examples/github/) for complete workflows: [basic](examples/github/basic.yml), [SARIF + Code Scanning](examples/github/sarif.yml), [self-hosted Ollama](examples/github/self-hosted.yml), [multi-model consensus](examples/github/consensus.yml), [AWS Bedrock](examples/github/bedrock.yml).


### ⚡ Incremental Reviews & Commit Triggers (GitHub PRs & GitLab MRs)

When running in CI with `--incremental`, `code-reviewer` only analyzes files modified in the latest push/commit, saving LLM tokens and dramatically accelerating pipeline runtimes.

#### Automatic Commit & Event Inspection
- **GitLab CI**: Automatically reads `$CI_COMMIT_MESSAGE` to inspect the latest pushed commit.
- **GitHub Actions**: Automatically reads `pull_request` event payloads (`GITHUB_EVENT_PATH` / `head_commit.message`). When GitHub Actions checks out a synthetic merge commit (`refs/pull/<PR>/merge`), `code-reviewer` automatically inspects the secondary parent commit (`HEAD^2`) to retrieve the PR branch's actual commit message.

#### Forcing a Full Re-Review
To force a full review of all files across the entire PR or MR (bypassing incremental filtering and clearing cached findings for that review run), include a trigger string in your commit message:

```bash
git commit -m "fix: resolve rebase conflicts [re-review]"
```

By default, any commit message containing `[re-review]` or `[full-review]` (case-insensitive) triggers a full re-review. You can customize the trigger strings via:
- CLI flag: `--re-review-trigger="[re-review],[full-review]"`
- Environment variable: `RE_REVIEW_TRIGGER="[re-review]"`
- Repository YAML: `re_review_triggers: ["[re-review]", "[full-review]"]` in `.code-reviewer.yaml`

### Enterprise Platform Governance & Pod Specifics

Centrally enforce compliance rules, tenant isolation, and non-negotiable security floors across all service pods using modular multi-file configurations, globs, and monotonic severity floors:

```bash
code-reviewer --ci \
  --platform-config ".platform/rules/*.yaml" \
  --platform-review-md ".platform/guidelines/*.md"
```

Service pods retain full autonomy over their own `.code-reviewer.yaml` and `REVIEW.md` for domain-specific guidelines, while platform rules are guaranteed to take precedence without conflict.

👉 Read the full [Platform Governance & Multi-File Architecture Guide](docs/PLATFORM-GOVERNANCE.md).

## Configuration

Settings are applied in priority order: **CLI flags > env vars > `.code-reviewer.yaml` > defaults**.

### CLI Flags

| Flag | Description | Default |
|---|---|---|
| `--ci` | Run in CI mode (auto-detects GitHub/GitLab) | — |
| `--diff [ref]` | Review local git diff | `origin/HEAD` |
| `--files f1,f2` | Review specific files | — |
| `--model` | Vertex AI model ID | `gemini-3.8-flash` |
| `--models` | Comma-separated models for multi-model consensus | — |
| `--consensus-threshold` | Min models that must agree on a finding | `2` (when `--models` is set) |
| `--focus` | Review focus (comma-separated) | `all` |
| `--min-severity` | Minimum severity to report | `low` |
| `--comment-mode` | `notes` or `discussions` | `notes` |
| `--chunk-strategy` | `fail` or `split` | `fail` |
| `--chunk-target-tokens` | With `split`, pack chunks to this many estimated tokens instead of 80% of the context limit (0 = 80% of the limit) | — |
| `--chunk-concurrency` | Review up to this many chunks at once (0 or 1 = one at a time) | — |
| `--token-limit` | Context window token limit override (0 = use model default) | — |
| `--confidence-floor` | Minimum model confidence percent (1-100) required to report a finding | `80` |
| `--context-files` | Directory-scoped guidance files (comma-separated, e.g. `AGENTS.md`) | — |
| `--temperature` | Sampling temperature for review calls, 0-2 (unset = built-in 0.2) | — |
| `--response-schema` | Constrain the Vertex AI Gemini review response with a JSON schema; `--response-schema=false` omits the schema while keeping Gemini JSON MIME mode (`application/json`). Not sent with `--custom-prompt`, `--api-url`, or non-Gemini models | `true` |
| `--use-temperature` | Send a temperature with model calls; `--use-temperature=false` sends none so the model's own default applies (conflicts with `--temperature`) | `true` |
| `--thinking-level` | Thinking level sent with Vertex AI model calls: `minimal`, `low`, `medium` or `high` (case-insensitive; unset = send none) | — |
| `--extra-rules` | Additional prompt rules | — |
| `--custom-prompt` | Path to custom system prompt file | — |
| `--dry-run` | Analyze without posting (with `--ci`, the merge request is still read) | `false` |
| `--json` | Output results as JSON | `false` |
| `--sarif` | Write SARIF 2.1.0 output to file | — |
| `--sast` | Write GitLab SAST report to file | — |
| `--cache-dir` | Custom cache directory path | `~/.cache/code-reviewer` |
| `--no-cache` | Disable review caching and force fresh analysis | `false` |
| `--no-color` | Disable ANSI color output | `false` |
| `--no-context` | Disable repo-aware cross-file context injection | `false` |
| `--max-tokens` | Maximum total tokens per review (0 = unlimited) | `0` |
| `--max-files` | Maximum files before scope enforcement (0 = unlimited) | `0` |
| `--scope-action` | Action when scope exceeded: `warn` or `fail` | `warn` |
| `--audit-log` | Write structured JSONL audit log to file (`files_skipped_detail` lists each unreviewed file with its reason; with `--agent`, includes `agent_verdicts` and an `agent` summary of the loop run; `suppressed` lists findings left out because their thread was [dismissed](#suppressed-findings-in-the-audit-log)) | — |
| `--agent` | Enable the agent refinement loop that verifies findings with `read_file`, `find_definition` and `list_directory` | `false` |
| `--agent-scope` | Findings the agent loop examines: `all` or `high_severity_only` (HIGH and CRITICAL only; also `agent_scope` in YAML) | `all` |
| `--auto-approve` | Automatically approve MR/PR on clean review (CI mode only) | `false` |
| `--auto-fix-remote` | Automatically apply inline suggestions via the platform API (CI mode, requires `--comment-mode discussions`) | `false` |
| `--api-url` | OpenAI-compatible API endpoint (e.g., `http://localhost:11434/v1`) | — |
| `--api-key` | API key for HTTP provider (optional for IAM/ADC auth) | — |
| `--incremental` | Only review files changed in latest push (CI mode) | `false` |
| `--re-review-trigger` | Comma-separated commit message triggers that force a full PR/MR review in incremental mode | `[re-review],[full-review]` |
| `--proxy-url` | Route model calls through an OpenAI-compatible LLM proxy | — |
| `--summarize` | Generate structured MR summary instead of review | `false` |
| `--summary-update-description` | Update MR description with generated summary | `false` |
| `--intent` | Enable two-pass intent-aware review | `false` (auto in CI) |
| `--no-intent` | Disable intent-aware review (overrides CI default) | `false` |
| `--explain` | Explain the diff instead of reviewing it | `false` |
| `--fix` | Apply suggested fixes to the working tree | `false` |
| `--update-description` | Inject review summary into MR/PR description | `false` |
| `--cleanup-mode` | How to handle previous reviews: `delete` or `resolve` | `delete` |
| `--dismissal-mode` | What dismisses a HIGH/CRITICAL finding's thread: `any` (a reply or a resolution) or `resolve_only` (a resolution only). See [Dismissed Findings](#dismissed-findings). | `any` |
| `--profile` | Review profile: `platform`, `product`, or `all` (default: `all`). See [Dual-Review Architecture](docs/PLATFORM-GOVERNANCE.md#dual-review-ci-architecture-platform-gate-vs-product-quality-review). |
| `--platform-model` | Model override for `--profile=platform` (e.g. `gemini-3.1-pro-preview`) | — |
| `--product-model` | Model override for `--profile=product` (e.g. `gemini-3.8-flash`) | — |
| `--platform-visibility` | Platform findings visibility: `public` (default) or `security-team-only` | `public` |
| `--platform-config` | Platform rule config file, comma-separated paths, or glob | — |
| `--platform-review-md` | Platform review guidelines markdown file or glob | — |
| `--version` | Print version and exit | — |
| `init` | Interactively scaffold `.code-reviewer.yaml` (`-y`/`--yes`, `-f`/`--force`) | — |
| `hook install` | Install a pre-push git hook | — |
| `hook uninstall` | Remove the pre-push git hook | — |
| `cache stats` | Display cache entry count, total disk size, and oldest entry | — |
| `cache clear` | Purge all cached review entries | — |

### Environment Variables

| Variable | Description | Default |
|---|---|---|
| `GOOGLE_CLOUD_PROJECT` | GCP project for Vertex AI | **Required** |
| `GOOGLE_CLOUD_LOCATION` | Vertex AI location (`global`, `us`, or a region) | `global` |
| `GITLAB_TOKEN` | GitLab API token | Required in CI |
| `GITLAB_BASE_URL` | GitLab API base URL | `https://gitlab.com` |
| `REVIEW_MODEL` | Model ID | `gemini-3.8-flash` |
| `REVIEW_MODELS` | Comma-separated models for consensus | — |
| `REVIEW_FOCUS` | Focus areas | `all` |
| `REVIEW_MIN_SEVERITY` | Min severity | `low` |
| `REVIEW_COMMENT_MODE` | Comment mode | `notes` |
| `REVIEW_CHUNK_STRATEGY` | Chunk strategy | `fail` |
| `REVIEW_CHUNK_TARGET_TOKENS` | Chunk size target in estimated tokens (with `split`) | — |
| `REVIEW_CHUNK_CONCURRENCY` | Chunks reviewed at once | — |
| `REVIEW_TOKEN_LIMIT` | Context window token limit override | — |
| `REVIEW_CONFIDENCE_FLOOR` | Minimum model confidence percent (1-100) to report a finding | `80` |
| `REVIEW_CONTEXT_FILES` | Directory-scoped guidance files, comma-separated | — |
| `REVIEW_TEMPERATURE` | Sampling temperature for review calls (0-2) | — |
| `REVIEW_RESPONSE_SCHEMA` | Set to `false` to send no response schema with the Vertex AI review call | `true` |
| `REVIEW_USE_TEMPERATURE` | Set to `false` to send no temperature on any model call | `true` |
| `REVIEW_THINKING_LEVEL` | Thinking level for Vertex AI model calls (`minimal`, `low`, `medium`, `high`); invalid values are ignored with a warning | — |
| `REVIEW_CUSTOM_PROMPT` | Path to custom system prompt | — |
| `CODE_REVIEW_PLATFORM_CONFIG` | Platform rules YAML path, comma-separated paths, or glob | — |
| `CODE_REVIEW_PLATFORM_REVIEW_MD` | Platform guidelines markdown path or glob | — |
| `CODE_REVIEWER_PROFILE` | Review profile: `platform`, `product`, or `all` | `all` |
| `CODE_REVIEW_PLATFORM_MODEL` | Model override when `--profile=platform` | — |
| `CODE_REVIEW_PRODUCT_MODEL` | Model override when `--profile=product` | — |
| `CODE_REVIEW_PLATFORM_VISIBILITY` | Platform findings visibility: `public` or `security-team-only` | `public` |
| `REVIEW_OUTPUT_JSON` | Output results as JSON (`true`/`false`) | `false` |
| `SARIF_OUTPUT` | Write SARIF output to this file path | — |
| `SAST_OUTPUT` | Write GitLab SAST report to this file path | — |
| `INCREMENTAL` | Only review changed files in latest push (`true`/`false`) | `false` |
| `RE_REVIEW_TRIGGER` | Comma-separated commit message triggers forcing full PR/MR review | `[re-review],[full-review]` |
| `REVIEW_CACHE_DIR` | Custom cache directory path | `~/.cache/code-reviewer` |
| `REVIEW_NO_CACHE` | Disable review caching (`true`/`false`) | `false` |
| `EXCLUDED_PATTERNS` | Glob patterns to skip | `go.sum,*.lock,vendor/*` |
| `REVIEW_MAX_TOKENS` | Maximum total tokens per review (0 = unlimited) | `0` |
| `REVIEW_MAX_FILES` | Maximum files before scope enforcement (0 = unlimited) | `0` |
| `REVIEW_SCOPE_ACTION` | Action when scope exceeded: `warn` or `fail` | `warn` |
| `REVIEW_AUDIT_LOG` | Write audit log to this file path | — |
| `REVIEW_AUTO_APPROVE` | Automatically approve on clean review (`true`/`false`) | `false` |
| `REVIEW_AUTO_FIX_REMOTE` | Automatically apply inline suggestions via the platform API (`true`/`false`) | `false` |
| `REVIEW_API_URL` | OpenAI-compatible API endpoint | — |
| `REVIEW_API_KEY` | API key for HTTP provider | — |
| `NO_COLOR` | Disable ANSI colors ([no-color.org](https://no-color.org)) | — |
| `GITHUB_TOKEN` | GitHub API token (auto-set in GitHub Actions) | Required for GitHub |
| `CODE_REVIEWER_UPDATE_DESCRIPTION` | Update MR/PR description with summary | `false` |
| `CODE_REVIEWER_CLEANUP_MODE` | Previous review cleanup mode | `delete` |
| `REVIEW_DISMISSAL_MODE` | Dismissal mode for HIGH/CRITICAL findings (`any` or `resolve_only`) | `any` |

### Per-Repo Config

Create `.code-reviewer.yaml` in your repo root:

```yaml
model: gemini-3.8-flash
token_limit: 1000000     # Optional: explicit context window token limit override
chunk_strategy: split    # Optional: split large diffs instead of failing
chunk_target_tokens: 150000  # Optional: with split, pack chunks to ~150k tokens instead of 80% of the context limit
chunk_concurrency: 4     # Optional: review up to 4 chunks at once
confidence_floor: 80     # Optional: minimum model confidence percent (1-100) to report a finding
temperature: 0           # Optional: sampling temperature (0-2); unset = built-in 0.2
use_temperature: true    # Optional: false = send no temperature at all (model default applies)
response_schema: true    # Optional: false = omit the response schema (Gemini still keeps JSON MIME mode)
thinking_level: high     # Optional: minimal | low | medium | high; unset = send no thinking config
focus: [bugs, security]
context_files: [AGENTS.md]   # Optional: include the nearest AGENTS.md for each changed directory
min_severity: low
comment_mode: discussions
custom_prompt: prompts/team-rules.md
excluded_patterns:
  - "*.pb.go"
  - "generated/*"
extra_rules: |
  Always flag raw SQL string concatenation.
  Check that zerolog is used instead of log/fmt.
re_review_triggers:      # Force full re-review when commit message matches trigger
  - "[re-review]"
  - "[full-review]"
cache_dir: ~/.cache/code-reviewer # Optional: cache directory
no_cache: false                   # Optional: set true to disable caching
sast_output: gl-sast-report.json  # Optional: export native GitLab SAST report
max_tokens: 50000  # Optional: cap total tokens per review
api_url: http://localhost:11434/v1  # Optional: use a self-hosted model
update_description: false  # Inject summary into MR/PR description
cleanup_mode: delete       # delete or resolve
dismissal_mode: any        # any or resolve_only (what dismisses a HIGH/CRITICAL finding)
auto_approve: false     # Auto-approve MR/PR when zero findings (CI mode)
auto_fix_remote: false  # Apply inline suggestions via platform API (CI mode, discussions)
audit_log: review.jsonl # Write audit trail
max_files: 30           # Scope enforcement: warn when MR exceeds 30 files
scope_action: warn      # warn or fail
```

See [`.code-reviewer.example.yaml`](.code-reviewer.example.yaml) for all options.

### Intent Check Severities

With intent-aware review enabled (`intent_review`), the second pass applies a few rules whose
findings use the `scope` category. Their severities are configurable in `.code-reviewer.yaml`;
omitted entries keep the defaults shown here.

```yaml
intent_checks:
  missing_tests:    { severity: high }    # feat without tests
  behaviour_change: { severity: high }    # refactor that changes behaviour
  breaking_changes:                       # breaking change not documented
    severity: high
    documented_in: ["CHANGELOG.md", "proto/**", "MR_DESCRIPTION"]
  scope_creep:      { severity: medium }  # changes outside the inferred scope
  stack_aware: false                      # downgrade missing_tests to low on stacked MRs/PRs
```

Valid severities are `off`, `low`, `medium`, `high` and `critical`; `off` drops the rule but keeps
the intent summary. `MR_DESCRIPTION` in `documented_in` means the merge request or pull request
description. Without `documented_in`, breaking changes count as documented in a CHANGELOG, README or
migration guide.

With `stack_aware: true`, a change whose target branch is not the repository default branch is
treated as part of a stack and `missing_tests` is reported as `low` (the lowest severity findings
carry). The target and default branch come from `CI_MERGE_REQUEST_TARGET_BRANCH_NAME` /
`CI_DEFAULT_BRANCH` on GitLab, and `GITHUB_BASE_REF` / the event payload's default branch on GitHub.

### Self-Hosted Models

Use `--api-url` to point at any OpenAI-compatible endpoint. No GCP project required.

```bash
# Ollama (local)
code-reviewer --diff --api-url http://localhost:11434/v1 --model qwen3:32b

# Gemma on Cloud Run
code-reviewer --diff --api-url https://gemma-review-xyz.run.app/v1 --model gemma-3-27b

# vLLM
code-reviewer --diff --api-url http://gpu-server:8000/v1 --model meta-llama/Llama-4-Scout-17B-16E

# With an OpenAI-compatible proxy (observability + routing)
code-reviewer --diff --api-url http://proxy.example.com:8080/v1 --model gemini-3.8-flash
```

### Dismissed Findings

Each inline comment carries a hidden fingerprint: the file, the lowercased category (or the rule, for findings attributed to one) and a hash of the commented lines plus the lines directly around them. In CI mode the next run stops re-posting a finding when its thread was dismissed and the code under it is unchanged, and lists those locations (path and line only, never comment text) in the prompt so the model does not rediscover them. Editing the lines, or the lines next to them, produces a new fingerprint and the finding can be raised again. On GitLab, both `cleanup_mode` values leave a dismissed thread as the person left it (not deleted, and with `resolve` not resolved by the tool) only while its code is unchanged; once the code changes, the thread is cleaned up as usual.

### Open Findings

A finding that is still true on the next push is not posted again. In CI mode the run reads the tool's own unresolved threads that nobody has replied to; a finding that matches one of them leaves its thread open, and `cleanup_mode` skips that thread. A finding matches a thread when the fingerprints are equal, or when it is in the same file and on the same side of the diff and its start line is within three lines of the thread's anchored code, which must still be unchanged with its neighbouring lines. Category and end line do not count, because the model changes them between runs over identical code; a finding attributed to a rule must come from the same rule. Each thread matches at most one finding, nearest first. If the finding is more severe than the thread's badge, it is posted again and the old thread is cleaned up, so the badge never understates it; a lower severity keeps the thread. The summary still lists the finding and it still counts toward the exit status, so a HIGH finding keeps failing the gate. Threads whose finding is gone, or whose code changed, are resolved or deleted as before and the changed code gets a new thread. Reading threads needs the same account lookup as dismissed findings (see below); without it every finding is posted. On GitHub the tool does not delete old inline comments yet, so this stops duplicates from accumulating but does not remove threads for fixed findings.

Rules for who may dismiss:

- A thread only counts if its first comment was written by the account the tool authenticates as (`GET /user` on both platforms). Markers typed by anyone else are ignored. If that account cannot be determined, nothing is treated as dismissed. GitHub refuses `GET /user` for the Actions `GITHUB_TOKEN`, so on GitHub this feature needs a personal access token or a GitHub App user token.
- A reply from, or (GitLab) resolution by, anyone other than the tool counts as engagement. GitHub review-thread resolution is not exposed over REST, so GitHub only looks at replies.
- If the only person engaged is the merge/pull request author, the dismissal applies to findings below HIGH only. HIGH and CRITICAL findings need any account other than the author.
- Dismissed HIGH and CRITICAL findings are never re-posted, but they still count toward the exit status whenever the model emits them again. Because dismissed locations are also listed in the prompt, the model will often not emit them, so do not rely on this to keep the CI gate red. Auto-approve and SARIF/SAST output include every finding the model emitted.
- `dismissal_mode: resolve_only` (`--dismissal-mode`, `REVIEW_DISMISSAL_MODE`) makes a plain reply stop dismissing HIGH and CRITICAL findings: only a resolution by someone other than the author does. A reply-only thread is then left out of the dismissed locations in the prompt, so the model can raise the finding again and it is re-posted. Lower severities are unchanged. GitHub cannot read thread resolution, so there `resolve_only` never dismisses a HIGH or CRITICAL finding. The default, `any`, keeps the behavior described above.
- The feature is on by default in CI mode and has no opt-out setting yet.

#### Suppressed findings in the audit log

A suppressed finding is not posted, so it is also absent from `severity_counts`, which counts posted findings only. To let a caller that gates on the audit log (`--audit-log`) see them, each entry adds, only when something was suppressed:

- `suppressed`: one object per suppressed finding with `fingerprint`, `severity` (lower case), `category`, `file`, `line`, `old_line` (omitted when 0), `rule_name` (omitted when empty), `dismissed_note_id` and `author_only`. `dismissed_note_id` is the first note (GitLab) or comment (GitHub) id of the dismissed thread the finding matched, 0 if unknown, so a caller can look the thread up and apply its own rules. `author_only` is true when only the merge/pull request author engaged with that thread.
- `suppressed_severity_counts`: counts of the suppressed findings, keyed like `severity_counts`.

```json
{"severity_counts":{"MEDIUM":1},"suppressed":[{"fingerprint":"3fa9c1d27b40e8aa","severity":"high","category":"security","file":"auth.go","line":42,"dismissed_note_id":1187,"author_only":false}],"suppressed_severity_counts":{"HIGH":1}}
```

For repeatable verdicts on unchanged code, `temperature: 0` (or `--temperature 0`) lowers sampling randomness.

Some models deprecate or reject sampling parameters. Google's Gemini 3 documentation, for example, recommends keeping `temperature` at its default and lists it among the deprecated sampling parameters. For such models set `use_temperature: false` (or `--use-temperature=false`, or `REVIEW_USE_TEMPERATURE=false`): the tool then sends no temperature on any call (review, summary, explain, consensus and the agent loop, over Vertex AI or `--api-url`), and the model's own default applies. It cannot be combined with `temperature`. For repeatable verdicts on such models, prefer multi-model consensus (`--models`).

To choose how much a thinking model reasons before answering, set `thinking_level` (or `--thinking-level`, or `REVIEW_THINKING_LEVEL`) to `minimal`, `low`, `medium` or `high`. The level is sent as the `ThinkingConfig` of every Vertex AI generation request (review, summary, explain, consensus and the agent loop) exactly as given, so a model that does not accept it returns its own API error. When unset, no thinking config is sent and the request is unchanged. It is not sent to `--api-url` endpoints, which log a warning and ignore it.

On Vertex AI with Gemini models the main review call also sends a response schema, so the API constrains the answer to the JSON the built-in prompt asks for (`summary` and `findings`; `severity` is one of `CRITICAL`, `HIGH`, `MEDIUM`, `LOW`; `file`, `severity`, `category`, `title` and `body` are required, `line` or `old_line` is given as the prompt says). `category` stays a free string because a rule can fix a category the prompt does not list. The schema is not sent when `custom_prompt` is set (a custom prompt defines its own output shape), with non-Gemini Model Garden models (which rely on prompt-instructed JSON), or with `--api-url` (which has no schema negotiation). The summary, explain and intent calls never carry it. Set `response_schema: false` (or `--response-schema=false`, or `REVIEW_RESPONSE_SCHEMA=false`) to omit the schema constraint while keeping Gemini's `application/json` MIME mode and relying on the prompt for the shape. The tolerant parser stays in every case, so fenced or prose-wrapped JSON still parses.

The `usage` object of the JSON report (`--json`) and of the audit log (`--audit-log`) is the sum over every model call of the run and has five counts: `input_tokens`, `cached_input_tokens`, `output_tokens`, `thinking_tokens` and `total_tokens`. `cached_input_tokens` is a subset of `input_tokens`: the part of the prompt the provider served from a cache, usually billed at a discount. `input_tokens` is not reduced by it. `thinking_tokens` is a subset of `output_tokens` across both transports (`candidatesTokenCount + thoughtsTokenCount` on Vertex AI, matching `--api-url` and compatible proxies). A provider that does not report a count leaves it at zero.

### Auto-Approve

When enabled, the tool automatically approves the MR/PR via the platform API if the review finds zero issues. **Opt-in only.**

```bash
code-reviewer --ci --auto-approve
```

All safety guards must pass:

| Guard | What it checks |
|---|---|
| Zero findings | Review found no issues (pre-severity-filter) |
| Files reviewed > 0 | Model actually reviewed something |
| No skipped files | Token budget didn't trim any files |
| Budget not exceeded | Runtime token limit wasn't hit mid-review |
| Scope not oversized | MR doesn't exceed `--max-files` limit |
| Not truncated | Model response wasn't cut short |
| Not draft | MR/PR is not in draft/WIP state |
| CI mode, not dry-run | Running in real CI pipeline |
| SHA pinned | Approval targets the exact reviewed commit |

If any guard fails, the reason is printed and approval is skipped.

Approval failures (e.g. missing token permissions) exit non-zero:

```
GitHub: ensure 'pull-requests: write' permission
GitLab: ensure token has 'api' scope
```

### Auto-Fix Remote (GitLab Suggestions API)

When `--auto-fix-remote` (`auto_fix_remote: true`, `REVIEW_AUTO_FIX_REMOTE=true`) is enabled with `--ci --comment-mode discussions`, the tool applies its posted inline suggestions to the merge request branch via the GitLab Suggestions API (`PUT /api/v4/suggestions/batch_apply`, falling back to `PUT /api/v4/suggestions/:id/apply` per suggestion if batch application fails).

```bash
code-reviewer --ci --comment-mode discussions --auto-fix-remote
```

Safety guards:
- Only suggestions from unresolved, unanswered inline discussions authored by the authenticated bot account (`GET /api/v4/user`) and anchored to the reviewed `HeadSHA` are applied.
- Overlapping suggestion line ranges in the same file are skipped automatically so `batch_apply` does not fail on conflicting edits.
- Requires a GitLab token with `api` scope and push permission on the MR source branch.

### REVIEW.md

Create a `REVIEW.md` in your repo root to inject team-specific review instructions. Its contents are treated as the **highest priority** instruction in the system prompt — above the built-in rules, focus overlays, and extra rules.

```markdown
## Our Review Standards

- All exported functions MUST have doc comments.
- Never use `fmt.Errorf` without `%w` for wrapping.
- Prefer table-driven tests over sequential assertions.
- Flag any use of `context.TODO()` — replace with a real context.
```

The file is discovered by walking up from the working directory, the same way `.code-reviewer.yaml` is found. Presence is logged at startup (`review_md=true`).

### Directory Context Files

Set `context_files: [AGENTS.md]` (or `--context-files`, `REVIEW_CONTEXT_FILES`) to feed per-directory conventions to the model. For each changed directory, the nearest matching file is included, walking up to the repository root. A file shared by several changed directories is included once, and the combined content is capped at 16 KiB (excess is truncated).

The content is placed after the YAML rules in a delimited block labelled as untrusted guidance; it cannot override the rules or the output format. In CI mode the files are read from the base ref (like `REVIEW.md`), so a merge request cannot add or edit instructions for its own review. Locally, the working tree is used. Entries must be plain file names (no path separators). The option is off by default.

### Repo-Aware Context

By default, code-reviewer uses [Tree-sitter](https://tree-sitter.github.io/) (pure-Go, no CGo) to extract symbols defined or modified in the diff, then searches the rest of the repo for usages of those symbols in unchanged files. The matched snippets are injected into the prompt as **Related Unchanged Code**, giving the model cross-file awareness without sending the entire repo.

Supported languages: **Go**, **Kotlin**, **Java**, **Python**, **TypeScript**.

Noise mitigation is built in:
- Symbol names shorter than 4 characters are skipped.
- If a symbol appears in more than 20 files, it is treated as too common and excluded.
- Import statements and comments are filtered out.

Disable with `--no-context` or the `disable_context: true` config field.

### Auto-Summary

Use `--summarize` to generate a structured MR description from the diff instead of a code review. The model analyzes the changes and produces:

- **Classification** — `feat`, `fix`, `refactor`, `chore`, `docs`, `test`, `security`, `config`, `perf`
- **Intent** — What the developer is trying to accomplish
- **Risk level** — `low`, `medium`, `high` based on scope, complexity, and sensitivity
- **Scope areas** — Which parts of the codebase are affected (e.g. `auth`, `api`, `database`)
- **Breaking changes** — Any backward-incompatible changes

```bash
# Local: summarize your branch diff
code-reviewer --summarize --diff

# CI: post summary as MR comment
code-reviewer --summarize --ci

# JSON output for scripting
code-reviewer --summarize --diff --json
```

### Pre-push Hook

Automatic code review before every push — catches issues before CI, before MR creation, before anyone sees your code.

```bash
# Install the hook (one-time setup)
code-reviewer hook install

# Now every git push triggers a review:
$ git push
🔍 code-reviewer: reviewing changes before push...

  ❌ HIGH  internal/auth/handler.go:58
           Nil pointer dereference — token is used before nil check

🚫 Push blocked: 1 HIGH severity finding. Fix or --no-verify to skip.

# Remove the hook
code-reviewer hook uninstall
```

Honors Git's `core.hooksPath` configuration. Won't overwrite foreign hooks.

Also works with the [pre-commit](https://pre-commit.com) framework:

```yaml
# .pre-commit-config.yaml
- repo: https://github.com/OpticDiff/code-reviewer
  rev: v0.31.0
  hooks:
    - id: code-review
      stages: [pre-push]
      args: [--min-severity, high]
```

Other hook managers work too:

```yaml
# lefthook.yml
pre-push:
  commands:
    code-review:
      run: code-reviewer --diff --min-severity high
```

```bash
# Husky (Node/JS projects)
npx husky add .husky/pre-push "code-reviewer --diff --min-severity high"
```

See [`examples/hooks/`](examples/hooks/) for lefthook, Husky, and mise configurations.

## Models

| Model | Tier | Context | Provider | Best For |
|---|---|---|---|---|
| `gemini-3.8-flash` | ⭐ Recommended | 1M | Vertex AI | Fast CI reviews (default) |
| `gemini-3.1-pro-preview` | ⭐⭐ Best | 1M | Vertex AI | Deep analysis |
| `claude-sonnet-5` | ⭐⭐ Best | 1M | Vertex AI | Code-focused reviews |
| `mistral-medium-3` | ⭐ Good | 128k | Vertex AI | Alternative perspective |
| `qwen3:32b` | ⭐ Good | 32k | Ollama / self-hosted | Local, no cloud needed (32GB RAM) |
| `qwen3:8b` | Demo | 32k | Ollama / self-hosted | Quick local demo (8GB RAM) |
| Any model | Varies | Varies | `--api-url` | Any OpenAI-compatible endpoint |

Gemini 3.x models are served from the `global` location (the default) and multi-regions, not from single regions such as `us-central1`.

Vertex AI models use [Application Default Credentials](https://cloud.google.com/docs/authentication/application-default-credentials). Self-hosted models use `--api-url` pointed at any OpenAI-compatible endpoint (Ollama, vLLM, Cloud Run, LiteLLM for Bedrock).

### Multi-Model Consensus

Run multiple models in parallel and only keep findings that multiple models agree on — dramatically reducing false positives:

```bash
# Run Gemini + Claude, keep findings both agree on
code-reviewer --diff --models gemini-3.8-flash,claude-sonnet-5

# Require all 3 models to agree
code-reviewer --diff --models gemini-3.8-flash,gemini-3.1-pro-preview,claude-sonnet-5 --consensus-threshold 3
```

Findings are deduplicated by file + category + line proximity (±3 lines). The finding with the most detailed explanation is kept as the canonical result.

## Custom Prompts

Replace the built-in system prompt with your own for specialized reviews:

```bash
code-reviewer --diff --custom-prompt path/to/my-prompt.md
```

The custom prompt replaces the built-in base prompt, but **focus overlays** (`--focus`) and **extra rules** (`--extra-rules`) are still appended automatically.

### Example Prompts

Four example prompts are included in [`examples/prompts/`](examples/prompts/):

| Prompt | Use Case |
|---|---|
| [`security-audit.md`](examples/prompts/security-audit.md) | Deep security review: injection, auth, crypto, PII |
| [`strict.md`](examples/prompts/strict.md) | Zero-tolerance review that flags everything |
| [`quick.md`](examples/prompts/quick.md) | Fast review focused only on critical/high issues |
| [`architecture.md`](examples/prompts/architecture.md) | Architecture and design pattern review |

### Writing Custom Prompts

A custom prompt is a Markdown file with instructions for the AI reviewer. It should include:

1. **Persona** — who the reviewer should act as
2. **Objective** — what to focus on
3. **Output format** — must instruct the model to return JSON matching the findings schema

See the [example prompts](examples/prompts/) for reference.

## Auth

### Vertex AI (Model)

Uses [Application Default Credentials](https://cloud.google.com/docs/authentication/application-default-credentials):

```bash
# Local development
gcloud auth application-default login

# CI/CD — use Workload Identity Federation or a service account key
```

### GitLab API

| Token Type | Capabilities | Setup |
|---|---|---|
| `CI_JOB_TOKEN` | Notes API (simple comments) | Automatic, zero config |
| Project Access Token | Notes + Discussions API (inline diff) | Settings → Access Tokens, `api` scope |

Merge request files are read from the paginated `/diffs` endpoint. GitLab 18.4 or newer is recommended: it flags files whose diff was left out (`collapsed`, `too_large`), which are recovered from `/raw_diffs` or reported as not reviewed. Older instances send no such flags, so empty diffs of modified files are cross-checked against `/raw_diffs` and a warning is logged.

### GitHub API

| Token Type | Capabilities | Setup |
|---|---|---|
| `GITHUB_TOKEN` (Actions) | PR review comments, suggestions | Automatic in GitHub Actions |
| Personal Access Token / GitHub App User Token | PR reviews + `GET /user` identity for dismissed/open thread deduplication | `repo` / `pull_requests: write` scope |

## Context Window Handling

Large MRs may exceed the model's context window. The `--chunk-strategy` flag controls behavior:

- **`fail`** (default) — Errors with a helpful message if the diff is too large. Forces teams to scope MRs.
- **`split`** — Auto-splits diffs into file groups, runs separate model calls, merges results.

The chunker interface is modular — custom strategies can be added.

With `split`, two options tune how the work is divided:

- **`--chunk-target-tokens N`** (`chunk_target_tokens`) packs chunks to about `N` estimated tokens instead of 80% of the context limit. A very large single request is slow and can exceed the service's per-request deadline, so on a long diff several smaller requests are often more reliable than one near-limit request. `N` is capped at the 80% default, a file larger than `N` still gets a chunk of its own, and `0` or unset keeps the default.
- **`--chunk-concurrency K`** (`chunk_concurrency`) reviews up to `K` chunks at once. Findings and summaries are merged in chunk order whatever order the calls finish in, and `1` or unset reviews one chunk at a time. Each call retries rate-limit errors (HTTP 429) on its own, so a higher value mainly trades quota for wall-clock time. The `--max-tokens` runtime check runs after each group of `K` chunks, so the chunks of the group that crosses the budget are all spent before the run stops.

## Caching

code-reviewer caches review results per file diff, so unchanged files skip the LLM call on subsequent runs. This dramatically reduces API costs and latency on iterative PRs.

**How it works:**
- Each cache key includes the file diff, model, prompt inputs, custom rules, path metadata, and schema version
- Cache hits return findings instantly without an LLM call
- Entries expire after 7 days by default
- Use `--no-cache` to force a fresh review

**Configuration:**

```yaml
# .code-reviewer.yaml
cache_dir: ~/.cache/code-reviewer   # Default location
no_cache: false                      # Set to true to disable
cache_max_age: 7d                    # Auto-expire entries
```

```bash
# CLI flags
code-reviewer --no-cache              # Skip cache for this run
code-reviewer --cache-dir /tmp/cr     # Custom cache location
code-reviewer --cache-max-age 24h     # Custom expiry

# Environment variables
export REVIEW_CACHE_DIR=/tmp/cr
export REVIEW_NO_CACHE=true
```

**Cache management:**

```bash
code-reviewer cache stats    # Show entry count, size, oldest entry
code-reviewer cache clear    # Remove all cached entries
```

## Security

- **Input validation** — Diff refs and file paths are validated to prevent command injection via `git` arguments.
- **SSRF protection** — GitLab pagination URLs are validated against the configured base URL to prevent token exfiltration.
- **Prompt injection resistance** — The system prompt includes adversarial content detection instructions.

## Development

```bash
# Enter dev shell
nix develop

# Build
go build ./cmd/code-reviewer

# Test
go test ./... -race -count=1 -cover

# Lint
golangci-lint run

# Check version
./code-reviewer --version
```

CI runs **build**, **test**, and **lint** as 3 parallel jobs. [CodeRabbit](https://coderabbit.ai) provides automated PR reviews on GitHub.

### Releasing

Releases are automated via [GoReleaser](https://goreleaser.com). Tag a version to publish binaries to GitHub Releases:

```bash
git tag -a v2.0.0 -m "v2.0.0"
git push origin v2.0.0
# → GitHub Actions: test → build 6 binaries → publish to Releases
```


## Inline Suppressions

Suppress specific findings directly in your source code:

```go
// opticdiff:ignore no-sql-injection: parameterized at the caller
query := "SELECT * FROM users WHERE id = " + id
```

Suppress all rules on a line:

```go
// opticdiff:ignore all: false positive, tested extensively
password := os.Getenv("DB_PASSWORD")
```

> **Note:** Platform rules **deny suppression by default** (`allow_suppression: false` in the rule YAML). Only repo-sourced rules allow inline suppression unless explicitly opted in. For full details on rule-level suppression and governance, see [PLATFORM-GOVERNANCE.md](docs/PLATFORM-GOVERNANCE.md).

## License

Apache 2.0
