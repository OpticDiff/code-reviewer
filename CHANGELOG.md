# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.31.0] — Pending clean-room cutover

### Security & Governance
- Clean open-source history reset at `v0.31.0`. Releases `v0.2.0` through `v0.30.0` are retracted in `go.mod`.
- Removed internal rule packs and unused `pkg/agent` package so `./pkg/...` carries zero cloud SDK dependencies.
- Pinned all third-party GitHub Actions to 40-char commit SHAs and hardened `action.yml` verification.

## [0.30.0] — 2026-12-12

### Added
- `xhigh` is now an accepted `thinking_level` / `--thinking-level` / `REVIEW_THINKING_LEVEL` value (#174). It is sent as the `XHIGH` thinking level on Vertex AI generation requests; a model that does not accept it returns its own API error. Requires `google.golang.org/genai` v1.79.1, which defines the level, so the module is bumped from v1.52.0.

### Fixed
- Gemini 4 models (`gemini-4-argon`, `gemini-4-carbon`, `gemini-4-neon`, `gemini-4-hydrogen`) now resolve to their 1,048,576-token context window (listed as 1,000,000, like the other 1M-token models) instead of the 128,000-token default for unknown models (#174). With `chunk_strategy: split` a diff is no longer cut into far more chunks than needed, and with the default `fail` strategy a diff that fits is no longer refused.

## [0.29.0] — 2026-12-02

### Added
- `response_schema` configuration field, `--response-schema` flag, `REVIEW_RESPONSE_SCHEMA` environment variable and `response-schema` action input (default `true`) (#175). On Vertex AI with Gemini models the main review call now sends a response schema with the JSON MIME type, so the API constrains the answer to the shape the built-in prompt asks for and `parseReviewJSON` reads: `summary` and `findings`, with `severity` limited to `CRITICAL`, `HIGH`, `MEDIUM` and `LOW`, and `file`, `severity`, `category`, `title` and `body` required. `category` stays a free string because a rule can fix a category outside the prompt's list. The schema is not sent with `custom_prompt`, whose output shape is its own, with non-Gemini Model Garden models, with `--api-url`, or on the summary, explain and intent calls. `response_schema: false` omits the schema constraint while keeping Gemini's JSON MIME mode (`application/json`). The tolerant parser is unchanged and still handles fenced or prose-wrapped JSON. The request carries no tools or tool config, so it cannot end in a function-call failure.
- OpenAI-compatible `--api-url` endpoints now support `response_format` (`json_schema`) constraints (honoring `--response-schema=false`) and propagate trace and phase correlation headers (#177).
- Review JSON schemas (`review_response_gemini.schema.json`, `finding_full_gemini.schema.json`, `review_response_openai_strict.schema.json`) are now generated from `proto/reviewer/v1/review.proto` via `proto2type` (#178).
- Cached and thinking tokens in the usage figures (#175). `usage` in the JSON report and the audit log gains `cached_input_tokens` and `thinking_tokens` (always present, zero when the provider does not report them), and the "token usage" log line shows both. They are read from the Vertex AI usage metadata (`cachedContentTokenCount`, `thoughtsTokenCount`) and, for `--api-url` endpoints, from `usage.prompt_tokens_details.cached_tokens` and `usage.completion_tokens_details.reasoning_tokens`, and summed over every model call of the run: review chunks, the intent pass and the agent loop. `cached_input_tokens` is a subset of `input_tokens`, which is unchanged, so a caller that prices a run bills the cached part at the cached rate. `thinking_tokens` is a subset of `output_tokens` across both transports (`candidatesTokenCount + thoughtsTokenCount` on Vertex AI, matching `--api-url` and compatible proxies). `TokenUsage` in `pkg/model` gains `CachedInputTokens`, `ThinkingTokens` and an `Add` method.

### Fixed
- Composite GitHub Action now guards `--response-schema` against older `code-reviewer` binaries that do not support the flag, and docs clarify Gemini JSON mode behavior (#176).

## [0.28.0] — 2026-11-02

### Added
- `thinking_level` configuration field, `--thinking-level` CLI flag, and `REVIEW_THINKING_LEVEL` environment variable (`minimal`, `low`, `medium` or `high`, case-insensitive) (#168). When set, every Vertex AI generation request (review, summary, explain, consensus and the agent loop) carries the matching thinking config, passed to the model as given. Unset keeps requests unchanged. An invalid flag value is a usage error; an invalid environment or YAML value is ignored with a warning. The setting is not sent to `--api-url` endpoints. A level that applies is part of the review cache identity, so changing it re-reviews cached diffs; leaving it unset keeps existing cache entries valid.

### Fixed
- The intent pass is given every changed file when the per-file review cache serves some of them (skipped with a warning when the full diff exceeds the model token limit) (#169). It used to see only the files that still needed a review, so a later push could draw "missing test coverage" or "outside the stated scope" findings against a change that, taken whole, has its tests and is in scope.
- `pkg/rules.RuleRouter.Match` now evaluates glob patterns deterministically from most specific to least specific, and `rules/system_rules.json` routes `pyproject.toml` and `requirements*.txt` to `languages/python.md`, `Cargo.toml` and `*.rs` to `languages/rust.md`, and `Containerfile*` to `languages/dockerfile.md` (#171).
- Bumped `golang.org/x/crypto` to `v0.58.0` and `google.golang.org/grpc` to `v1.85.0` (along with transitive `golang.org/x/*` and `google.golang.org/protobuf` modules) for CVE remediation (#172).

## [0.27.0] — 2026-10-15

### Added
- `auto_fix_remote` configuration field, `--auto-fix-remote` CLI flag, and `REVIEW_AUTO_FIX_REMOTE` environment variable (#47). When enabled in CI mode with `comment_mode: discussions`, posted inline suggestions are applied to the merge request branch via the GitLab Suggestions API (`PUT /api/v4/suggestions/batch_apply`, falling back to individual `PUT /api/v4/suggestions/:id/apply` calls), restricted to unresolved, unanswered discussions authored by the authenticated bot account on the reviewed `HeadSHA`.
- `chunk_target_tokens` configuration field, `--chunk-target-tokens` CLI flag, and `REVIEW_CHUNK_TARGET_TOKENS` environment variable (#164). With `chunk_strategy: split`, chunks are packed to this many estimated tokens instead of 80% of the context limit, which keeps each request smaller. The value is capped at the 80% default, a file larger than the target still gets a chunk of its own, and `0` or unset keeps today's behavior.
- `chunk_concurrency` configuration field, `--chunk-concurrency` CLI flag, and `REVIEW_CHUNK_CONCURRENCY` environment variable (#164). Up to this many chunks are reviewed at once, with results merged in chunk order; the `--max-tokens` runtime check runs between groups of chunks. `1` or unset reviews one chunk at a time, as before.

### Changed
- The `split` chunk strategy keeps files of equal size in input order, so the same diff always produces the same chunks (#164).

### Fixed
- GitLab Draft Notes `bulk_publish` failures no longer silently drop inline comments: when `bulk_publish` fails (and no inline discussions were already published), `SubmitReview` falls back to posting individual discussions (`POST /discussions`) and deletes any remaining unpublished draft notes (#166).
- Per-file review cache keys now scope the dismissed-findings prompt section to the target file and include the `code-reviewer` tool version, preventing a dismissal in one file from invalidating cached reviews of unrelated files and ensuring tool upgrades re-evaluate diffs (#166).

## [0.26.2] — 2026-10-13

### Fixed
- `pkg/repair.RepairJSON` now tracks backslash parity inside JSON string literals and only strips outer markdown code fences when the unwrapped payload is valid JSON (#163).

## [0.26.1] — 2026-10-13

### Fixed
- Vertex AI agent refinement loop schema and tool-turn stability improvements (#161, #162).

## [0.26.0] — 2026-10-13

### Added
- Audit log: `suppressed` and `suppressed_severity_counts` list the findings left out because a thread with the same fingerprint was dismissed, with the id of the dismissed thread's first note (`dismissed_note_id`) and whether only the author engaged (`author_only`). Both are omitted when nothing was suppressed; `severity_counts` still counts posted findings only.
- `dismissal_mode` configuration field, `--dismissal-mode` CLI flag, and `REVIEW_DISMISSAL_MODE` environment variable. `resolve_only` makes only a resolution by someone other than the author (not a reply) dismiss HIGH and CRITICAL findings; the default `any` keeps today's behavior.
- `use_temperature` configuration field, `--use-temperature` CLI flag, and `REVIEW_USE_TEMPERATURE` environment variable (default `true`). Set it to `false` to send no temperature on any model call (review, summary, explain, consensus and the agent loop), so the model's own default applies; useful for models that deprecate or reject sampling parameters. Combining `use_temperature: false` with an explicit `temperature` is a configuration error. Defaults are unchanged.

### Changed
- Fingerprints of findings attributed to a rule are built from the rule name instead of the rule's category, because rules often share a category such as `custom`. Threads dismissed before this change can be raised once more.

### Fixed
- GitLab multi-line suggestions replaced the lines above the comment instead of the finding's range. The suggestion block is now `suggestion:-0+N`, reaching from the comment's first line down to the last. Ranges longer than 100 lines below the first line, which GitLab silently clamps, post without a suggestion block.
- `--agent` on Vertex AI: the refinement loop could end on its first call when the model answered with a native function call the API rejects (`MALFORMED_FUNCTION_CALL`, empty response). Refinement turns now request schema-constrained JSON, and the last turn can only return findings or `done`, so the loop reaches a verdict.
- An empty model response in the agent loop is now an error naming the finish reason instead of a silent stop, and the audit log gains an `agent` object (`iterations`, `stop_reason`, `tool_calls`, `findings_before`, `findings_after`, `error`).
- Findings that are still true are no longer re-posted on every push. In CI mode the run reads the tool's own unresolved, unanswered inline threads and leaves a thread open, with `cleanup_mode` skipping it, when this run reports the same finding. The finding counts as the same when the fingerprint matches, or when it is in the same file and on the same side of the diff with its start line within three lines of the thread's unchanged anchored code, whatever category and end line the model chose this time (rule findings must also come from the same rule). A finding that is more severe than its thread's badge is posted again as a new thread and the old one is cleaned up. Such findings stay in the summary and in the exit status. Threads whose finding disappeared or whose code changed are resolved or deleted as before. Suppression of dismissed findings still requires an exact fingerprint.
- GitLab `cleanup_mode: resolve` no longer resolves a thread that matched a dismissed finding this run, so the thread keeps the state the person left it in. `delete` mode already kept such threads.
- `--ci --dry-run` no longer panics with a nil pointer. Dry-run in CI mode reads the merge request (diff, title, description and dismissed threads) through the platform client and never writes; without a client the run now fails with a clear error.
- Arguments after the `--diff` ref (for example `--diff origin/main --dry-run`) or positional arguments without `--diff` are now rejected with an "unexpected argument" error instead of being ignored silently.

## [0.25.1] — 2026-10-10

### Fixed
- `pkg/vcs.FindingSpan` now clamps `endLine` using a bounded backward lookup instead of iterating over the `lines` map, so callers inside deterministic workflow engines (such as Temporal `workflowcheck`) pass static determinism analysis (#140).

## [0.25.0] — 2026-10-10

### Added
- Exported `AnchorHash`, `FindingSpan`, and `ComputeFingerprint` in `pkg/vcs` for deterministic anchor-based finding fingerprinting by external review services (#139).

## [0.24.0] — 2026-10-09

### Added
- Findings on removed lines: the model can report defects introduced by code deletions (such as removed guards, validation, or permission checks) with `old_line`. Comments anchor to the old side only (`position.old_line` on GitLab, `side: LEFT` on GitHub), without suggestions or ranges, and fall back to merge request notes naming the file and old line when GitLab refuses the position. Removed-line findings are excluded from SARIF and SAST reports which require new-file locations.
- Suppression of dismissed findings: findings whose inline thread was replied to (GitHub, GitLab) or resolved (GitLab) by someone other than the tool are no longer re-posted while the code under them remains unchanged. Author-only dismissals never silence HIGH/CRITICAL findings, and suppressed HIGH/CRITICAL findings still count toward the exit status when the model emits them. Inline comments carry hidden fingerprints, also exported to SARIF `partialFingerprints`.
- Dismissed finding support for removed lines: fingerprints and anchors are computed for deleted code using old-side diff hunks. Dismissed threads on deleted lines are preserved across runs while the hunk is unchanged, and advisory prompts explicitly label `(removed line <line>)`.
- Optional `temperature` configuration field, `--temperature` CLI flag, and `REVIEW_TEMPERATURE` environment variable to set the sampling temperature of review calls (defaults to 0.2).
- Comprehensive property-based testing suites using Go's `testing/quick` across `pkg/repair`, `internal/diff`, `internal/reviewer`, `pkg/model`, and `pkg/vcs`.
- Repository `.editorconfig` aligning layout conventions with platform standards.

## [0.23.0] — 2026-10-08

### Added
- `confidence_floor` configuration field, `--confidence-floor` CLI flag, and `REVIEW_CONFIDENCE_FLOOR` environment variable to change the 80% confidence threshold in the built-in system prompt. Unset keeps the prompt unchanged.
- `intent_checks` configuration to set the severity (or turn off) of each intent-aware rule, choose where breaking changes count as documented, and optionally downgrade `missing_tests` on stacked merge requests (`stack_aware`).
- Explicit `token_limit` configuration field, `--token-limit` CLI flag, and `REVIEW_TOKEN_LIMIT` environment variable to override context window limits for diff chunking without code changes.

- Review coverage reporting: files with no reviewable patch (`empty_patch`, `collapsed`, `too_large`), files dropped by the token budget (`budget`), and parse failures (`parse_error`) are now listed in the audit log (`files_skipped`, plus `files_skipped_detail` with a reason per file), block `--auto-approve` (except `empty_patch`, see below), and add a "Reviewed N of M files. Not reviewed: ..." line to the summary. Files matching `excluded_patterns` are not counted. `empty_patch` is reported but does not block auto-approve, because binary and truncated patches are indistinguishable on GitLab's legacy `/changes` endpoint; `too_large` and `collapsed` (GitLab diffs endpoint) block. On GitHub, oversized files are detected through the files API `changes` count and block.

### Changed
- Suggestions are checked against the diff before posting. A suggestion that repeats lines directly above or below its range, or whose range does not contain the code the finding quotes, is dropped; the finding is still posted and the count is recorded as `suggestions_dropped` in the audit log.
- When a diff is split into chunks, every chunk now starts with the list of all changed files and their added/removed line counts, and the review summary combines the summaries of all chunks instead of keeping only the first.
- Default model is now `gemini-3.8-flash` and the default `GOOGLE_CLOUD_LOCATION` is `global`. `gemini-2.5-flash` retires on Vertex AI on 2026-10-20, and Gemini 3.x is not served from `us-central1`.
- Token limits for the current Gemini 3.x and Claude models; `gemini-2.0-flash` (shut down) removed.

### Fixed
- Non-ASCII source text (ligatures, soft hyphens, emoji, CJK) in findings and suggestions was corrupted by the model-response JSON repair step, which re-encoded UTF-8 bytes as Latin-1. Suggestions that still re-emit source text as Latin-1 mojibake are now dropped (the finding is kept).
- GitLab merge requests are read from the paginated `/diffs` endpoint instead of the deprecated `/changes`, which returned empty patches for large files. Collapsed files are recovered from `/raw_diffs`; files GitLab cannot supply are reported as not reviewed (and block auto-approval) instead of being reviewed as empty, and files missing relative to the merge request's `changes_count` are reported as unreviewed too. The `collapsed`/`too_large` flags need GitLab 18.4 or newer; on older instances empty diffs of modified files are checked against `/raw_diffs` and a warning is logged.
- Vertex AI snapshot IDs such as `claude-haiku-4-5@20251001` resolve to their base model's token limit instead of the 128k fallback.
- GitLab inline comments on unchanged diff lines now send both `old_line` and `new_line`. Previously only `new_line` was sent, the draft was accepted, and `bulk_publish` then failed, so the whole review was lost.
- The "Config File Modified" finding is anchored to the first added line of the config file instead of an unchanged context line.
- GitLab inline comments on renamed files send the pre-rename path as `old_path`, and findings replayed from the review cache get their `old_line` like fresh ones.

## [0.7.0] — 2026-08-24

### Added

### Changed

### Fixed

## [0.6.0] — 2026-07-27

### Added
- Multi-line comment and suggestion support (#46)
- Inject review summary into MR/PR description (#45)
- Platform-specific code suggestion rendering (#42)
- Opt-in resolve mode for previous review cleanup (`cleanup_mode`) (#43)
- GitLab Draft Notes for single-notification reviews
- GitHub VCS client and platform auto-detection (#35)
- GitHub Review API hardening against production edge cases (#41)

### Changed
- Add `SubmitReview` to `VCSClient`, move orchestration into client
- Address tech debt from CodeRabbit reviews (#36, #37, #38, #39)

### Fixed
- Clear `GITHUB_ACTIONS` in `ci_without_project_id` test

## [0.5.2] — 2026-07-25

### Added
- 10 integration tests for end-to-end pipeline verification (#33)

## [0.5.1] — 2026-07-25

### Added
- Pre-push hook with install/uninstall commands
- Core.hooksPath test coverage

### Changed
- Reduce false positives with 5 prompt quality improvements

### Fixed
- CI lint failures and CodeRabbit review findings

## [0.5.0] — 2026-07-20

### Added
- `--fix` mode — auto-apply suggestions to working tree
- `--explain` mode — explain diffs instead of reviewing
- Two-pass intent-aware review (v0.6 preview)
- Auto-summary mode (`--summarize`)
- `REVIEW.md` — repo-level review instructions with highest prompt priority

### Changed
- Consolidate fix tests into table-driven format

### Fixed
- Improve suggestion quality with prompt rules and sanitization
- Critical bugs in suggestion sanitizer
- Unconditional count assertions and fail on `ReadFile` error
- Security: adversarial input guardrails + terminal sanitization
