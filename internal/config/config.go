// Package config handles configuration loading from flags, environment
// variables, and .code-reviewer.yaml files. Priority: flags > env > yaml > defaults.
package config

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/OpticDiff/code-reviewer/v2/internal/model"
)

// Severity levels for filtering findings.
type Severity int

const (
	SeverityLow Severity = iota
	SeverityMedium
	SeverityHigh
	SeverityCritical
)

// String returns the string representation of a Severity.
func (s Severity) String() string {
	switch s {
	case SeverityLow:
		return "LOW"
	case SeverityMedium:
		return "MEDIUM"
	case SeverityHigh:
		return "HIGH"
	case SeverityCritical:
		return "CRITICAL"
	default:
		return "UNKNOWN"
	}
}

// ParseSeverity converts a string to a Severity level.
func ParseSeverity(s string) (Severity, error) {
	switch strings.ToUpper(strings.TrimSpace(s)) {
	case "LOW":
		return SeverityLow, nil
	case "MEDIUM":
		return SeverityMedium, nil
	case "HIGH":
		return SeverityHigh, nil
	case "CRITICAL":
		return SeverityCritical, nil
	default:
		return SeverityLow, fmt.Errorf("unknown severity: %q (valid: low, medium, high, critical)", s)
	}
}

// CommentMode determines how findings are posted to GitLab.
type CommentMode string

const (
	CommentModeNotes       CommentMode = "notes"
	CommentModeDiscussions CommentMode = "discussions"
)

// CleanupMode determines how previous bot comments are handled.
type CleanupMode string

const (
	CleanupModeDelete  CleanupMode = "delete"  // Delete old comments (default).
	CleanupModeResolve CleanupMode = "resolve" // Resolve old discussions (GitLab only; GitHub falls back to delete).
)

// DismissalMode determines what counts as a person dismissing a HIGH or
// CRITICAL finding's thread. Lower severities are dismissed by any reply or
// resolution either way.
type DismissalMode string

const (
	DismissalModeAny         DismissalMode = "any"          // A reply or a resolution by someone other than the author (default).
	DismissalModeResolveOnly DismissalMode = "resolve_only" // Only a resolution by someone other than the author (GitLab only; GitHub never dismisses HIGH).
)

// ChunkStrategy determines how large diffs are handled.
type ChunkStrategy string

const (
	ChunkStrategyFail  ChunkStrategy = "fail"
	ChunkStrategySplit ChunkStrategy = "split"
)

// ConfigError represents a configuration error (exit code 2).
// Invalid flags, missing required config, conflicting options.
type ConfigError struct{ Err error }

func (e *ConfigError) Error() string { return e.Err.Error() }
func (e *ConfigError) Unwrap() error { return e.Err }

// InfraError represents an infrastructure error (exit code 3).
// LLM unreachable, VCS API failure, authentication errors.
type InfraError struct{ Err error }

func (e *InfraError) Error() string { return e.Err.Error() }
func (e *InfraError) Unwrap() error { return e.Err }

// Config holds all configuration for a code-reviewer run.
type Config struct {
	// Input mode (exactly one should be set).
	CIMode   bool
	DiffRef  string // empty means origin/HEAD
	Files    []string
	DiffMode bool // true if --diff was passed

	// Cache settings.
	CacheDir    string
	NoCache     bool
	CacheMaxAge time.Duration

	// Model settings.
	Model              string
	Models             []string // Multiple models for consensus mode.
	ConsensusThreshold int      // Min models that must agree on a finding (default: 2).
	TokenLimit         int      // Context window limit override in tokens (0 = use model default).
	ConfidenceFloor    int      // Minimum confidence percent (1-100) the model needs to report a finding (0 = built-in default of 80).
	Temperature        *float64 // Sampling temperature override (nil = provider default).
	DisableTemperature bool     // Send no temperature on any model call; the model's own default applies.
	DisableResponseSchema bool  // Omit the response schema on Vertex AI Gemini review calls (Gemini still keeps JSON MIME mode and relies on the prompt for the shape).
	ThinkingLevel      string   // Thinking level sent on Vertex AI generation requests: minimal, low, medium, high or xhigh ("" = send none).
	GCPProject         string
	GCPLocation        string
	ChunkStrategy      ChunkStrategy
	ChunkTargetTokens  int    // With the split strategy, pack chunks to this many estimated tokens instead of 80% of the context limit (0 = 80% of the limit).
	ChunkConcurrency   int    // Chunks reviewed at once (0 or 1 = one at a time).
	APIURL             string // HTTP provider: OpenAI-compatible endpoint URL.
	APIKey             string // HTTP provider: API key (optional, e.g. for IAM/ADC auth).

	// Review settings.
	Focus        []string
	ContextFiles []string // Directory-scoped guidance file names (e.g. AGENTS.md) to include for changed directories.
	MinSeverity  Severity
	ExtraRules   string
	CustomPrompt string // Path to custom system prompt file.
	Incremental      bool     // Only review files changed in the latest push (CI mode).
	ReReviewTriggers []string // Commit message substrings that force a full MR review in incremental mode (default: [re-review], [full-review]).
	ReviewMD         string   // Contents of REVIEW.md (repo-level review instructions).

	// Output settings.
	CommentMode   CommentMode
	CleanupMode   CleanupMode
	DismissalMode DismissalMode
	DryRun        bool
	OutputJSON  bool
	NoColor     bool   // Disable ANSI color output.
	SARIFOutput string // Path to write SARIF 2.1.0 output file.
	SASTOutput  string // Path to write GitLab SAST report.
	Version     string // Tool version for SARIF/SAST reports.
	AuditLog    string // Path to write JSONL audit log.
	ProxyURL    string // Optional: OpenAI-compatible LLM proxy URL for observability.
	UpdateDescription bool

	// GitLab settings.
	GitLabToken   string
	GitLabBaseURL string
	SkipDraftMRs  bool

	// GitHub settings.
	GitHubToken   string
	GitHubBaseURL string // Default: https://api.github.com

	// Platform detection: "gitlab", "github", or "" (auto-detect from CI env).
	Platform string

	// CI auto-detected.
	CIProjectID       string
	CIMergeRequestID  string
	CIDiffBaseSHA     string // Reserved: loaded from CI_MERGE_REQUEST_DIFF_BASE_SHA for future incremental review.
	CICommitBeforeSHA string // Loaded from CI env; reserved for future use.
	CICommitMessage   string // Loaded from CI env (e.g. CI_COMMIT_MESSAGE); used for commit triggers.

	// Exclusions.
	ExcludedPatterns []string

	// Context discovery.
	DisableContext bool // Skip repo-aware context discovery (--no-context).

	// Summary mode.
	Summarize                bool // Generate MR summary instead of review.
	SummaryUpdateDescription bool // Update MR description with the generated summary.

	// Intent-aware review (two-pass).
	IntentReview   bool // Enable two-pass intent-aware review.
	NoIntentReview bool // Explicitly disable (overrides CI default).

	// IntentChecks configures the severities of the intent-aware rules.
	IntentChecks model.IntentChecks

	// Explain mode.
	Explain bool // Explain the diff instead of reviewing it.

	// Fix mode.
	Fix           bool // Apply suggested fixes to the working tree.
	AutoFixRemote bool // Apply posted inline suggestions to the MR/PR source branch via the platform API (CI mode only).

	// Auto-approve.
	AutoApprove bool // Automatically approve MR/PR when review finds no issues.

	// Budget.
	MaxTokens int // Maximum total tokens per review (0 = unlimited).

	// Agent refinement loop.
	AgentLoop          bool          // Enable agent refinement loop.
	AgentMaxIterations int           // Max refinement iterations (default 3).
	AgentTimeout       time.Duration // Wall-clock timeout for agent loop (default 3m).
	AgentScope         string        // Findings the agent loop examines: "all" (default) or "high_severity_only".

	// Scope enforcement.
	MaxFiles    int
	ScopeAction string

	// Custom rules.
	Rules []Rule

	// Platform governance settings.
	PlatformConfig          string            // Path, comma-separated paths, or glob for platform YAML rules/config.
	PlatformReviewMD        string            // Path, comma-separated paths, or glob for platform markdown guidelines.
	PlatformRules           []Rule            // Aggregated rules loaded from all platform configs.
	PlatformReviewMDContent string            // Merged markdown instructions from platform guidelines.
	PlatformMinSeverity     *Severity         // Baseline severity floor enforced by platform.
	PlatformRuleFileHashes  map[string]string // Filename -> SHA-256 for audit trail.
	PlatformAutoDiscovered  bool              // True if platform config/markdown was auto-discovered from local repo.

	// Review profile isolation.
	Profile            string // Review profile: "platform", "product", or "all" (default: "all").
	PlatformModel      string // Model override when profile=platform.
	ProductModel       string // Model override when profile=product.
	PlatformVisibility string // Visibility for platform findings: "public" (default) or "security-team-only".
}

// EffectiveModel returns the model to use for the current profile.
// Per-profile overrides (--platform-model, --product-model) take precedence
// over the base --model when the matching profile is active.
func (c *Config) EffectiveModel() string {
	switch c.Profile {
	case "platform":
		if c.PlatformModel != "" {
			return c.PlatformModel
		}
	case "product":
		if c.ProductModel != "" {
			return c.ProductModel
		}
	}
	return c.Model
}

// repoConfig represents the .code-reviewer.yaml file.
type repoConfig struct {
	Model            string   `yaml:"model"`
	TokenLimit       int      `yaml:"token_limit"`
	ConfidenceFloor  int      `yaml:"confidence_floor"`
	Temperature      *float64 `yaml:"temperature"`
	UseTemperature   *bool    `yaml:"use_temperature"`
	ResponseSchema   *bool    `yaml:"response_schema"`
	ThinkingLevel    string   `yaml:"thinking_level"`
	Focus            []string `yaml:"focus"`
	ContextFiles     []string `yaml:"context_files"`
	MinSeverity      string   `yaml:"min_severity"`
	CommentMode      string   `yaml:"comment_mode"`
	CleanupMode      string   `yaml:"cleanup_mode"`
	DismissalMode    string   `yaml:"dismissal_mode"`
	ChunkStrategy    string   `yaml:"chunk_strategy"`
	ChunkTargetTokens int      `yaml:"chunk_target_tokens"`
	ChunkConcurrency  int      `yaml:"chunk_concurrency"`
	CacheDir         string   `yaml:"cache_dir"`
	NoCache          *bool    `yaml:"no_cache"`
	CacheMaxAge      string   `yaml:"cache_max_age"` // e.g. "7d", "24h"
	ExcludedPatterns []string `yaml:"excluded_patterns"`
	ExtraRules       string   `yaml:"extra_rules"`
	OutputJSON       bool     `yaml:"output_json"`
	SASTOutput       string   `yaml:"sast_output"`
	AuditLog                 string   `yaml:"audit_log"`
	CustomPrompt             string   `yaml:"custom_prompt"`
	ProxyURL                 string   `yaml:"proxy_url"`
	MaxTokens                int      `yaml:"max_tokens"`
	MaxFiles                 int      `yaml:"max_files"`
	ScopeAction              string   `yaml:"scope_action"`
	APIURL                   string   `yaml:"api_url"`
	Summarize                bool     `yaml:"summarize"`
	SummaryUpdateDescription bool     `yaml:"summary_update_description"`
	UpdateDescription        *bool    `yaml:"update_description"`
	IntentReview             *bool    `yaml:"intent_review"`
	AutoApprove              *bool    `yaml:"auto_approve"`
	AutoFixRemote            *bool    `yaml:"auto_fix_remote"`
	ReReviewTriggers         []string `yaml:"re_review_triggers"`
	Rules                    []Rule   `yaml:"rules"`
	PlatformConfig           string   `yaml:"platform_config"`
	PlatformReviewMD         string   `yaml:"platform_review_md"`
	AgentLoop                *bool    `yaml:"agent_loop"`
	AgentMaxIterations       int      `yaml:"agent_max_iterations"`
	AgentTimeout             string   `yaml:"agent_timeout"`
	AgentScope               string   `yaml:"agent_scope"`

	IntentChecks *model.IntentChecks `yaml:"intent_checks"`
}

// DefaultExcludedPatterns are file patterns excluded by default.
var DefaultExcludedPatterns = []string{
	"go.sum",
	"*.lock",
	"package-lock.json",
	"yarn.lock",
	"vendor/*",
	"node_modules/*",
}

// Load builds a Config by merging defaults, .code-reviewer.yaml, env vars, and flags.
// Priority: flags > env > yaml > defaults.
func Load() (*Config, error) {
	cfg := &Config{
		Model:            "gemini-3.8-flash",
		GCPLocation:      "global",
		Focus:            []string{"all"},
		MinSeverity:      SeverityLow,
		CommentMode:      CommentModeNotes,
		CleanupMode:      CleanupModeDelete,
		DismissalMode:    DismissalModeAny,
		ChunkStrategy:    ChunkStrategyFail,
		GitLabBaseURL:    "https://gitlab.com",
		GitHubBaseURL:    "https://api.github.com",
		SkipDraftMRs:       true,
		ExcludedPatterns:   DefaultExcludedPatterns,
		ReReviewTriggers:   []string{"[re-review]", "[full-review]"},
		ScopeAction:        "warn",
		CacheMaxAge:        7 * 24 * time.Hour,
		AgentMaxIterations: 3,
		AgentTimeout:       3 * time.Minute,
	}

	// Pre-detect profile from CLI args and env so we can gate config loading.
	// CLI flag takes precedence over env var.
	cfg.Profile = preDetectProfile()

	// Layer 1: .code-reviewer.yaml (if exists).
	// Skipped entirely when --profile platform: repo config cannot influence platform review.
	if cfg.Profile != "platform" {
		if err := cfg.loadRepoConfig(); err != nil {
			return nil, fmt.Errorf("loading .code-reviewer.yaml: %w", err)
		}
	} else {
		slog.Info("profile=platform: skipping .code-reviewer.yaml and repo REVIEW.md")
	}

	// Layer 2: Environment variables.
	cfg.loadEnv()

	// Layer 3: Flags (highest priority).
	if err := cfg.loadFlags(); err != nil {
		return nil, fmt.Errorf("parsing flags: %w", err)
	}

	// Auto-detect CI environment.
	cfg.loadCIEnv()

	// Layer 4: Platform configuration and guidelines.
	// Always loaded — even for product profile, rule names are needed
	// by filterFindingsByProfile to exclude platform-attributed findings.
	if err := cfg.loadPlatformConfig(); err != nil {
		return nil, fmt.Errorf("loading platform config: %w", err)
	}

	// Intent review: default on in CI, off in local.
	// Explicit --no-intent or REVIEW_INTENT=false overrides.
	if cfg.NoIntentReview {
		cfg.IntentReview = false
	} else if !cfg.IntentReview && cfg.CIMode {
		// Auto-enable in CI unless explicitly disabled.
		cfg.IntentReview = true
	}

	if err := cfg.validate(); err != nil {
		return nil, err
	}

	return cfg, nil
}

// preDetectProfile reads the profile from CLI args and env vars before
// the full config loading pipeline runs. This allows profile-aware gating
// of repo config and platform config loading.
// Priority: CLI --profile flag > CODE_REVIEWER_PROFILE > CODE_REVIEW_PROFILE.
func preDetectProfile() string {
	// Check CLI args for --profile. Use last-value semantics to match
	// Go's flag package (last flag wins when duplicated).
	var result string
	args := os.Args[1:]
	for i, arg := range args {
		if arg == "--profile" && i+1 < len(args) {
			result = args[i+1]
		}
		if strings.HasPrefix(arg, "--profile=") {
			result = strings.TrimPrefix(arg, "--profile=")
		}
	}
	if result != "" {
		return result
	}
	// Fall back to env vars.
	if v := os.Getenv("CODE_REVIEWER_PROFILE"); v != "" {
		return v
	}
	if v := os.Getenv("CODE_REVIEW_PROFILE"); v != "" {
		return v
	}
	return ""
}

func (c *Config) loadRepoConfig() error {
	// Walk up from cwd to find .code-reviewer.yaml and REVIEW.md.
	dir, err := os.Getwd()
	if err != nil {
		return nil // Non-fatal: skip yaml config.
	}

	var foundYAML, foundReviewMD bool
	for {
		// Check if we've reached a repo root (.git boundary).
		gitDir := filepath.Join(dir, ".git")
		_, gitErr := os.Stat(gitDir)
		atRepoRoot := gitErr == nil

		// Try to load .code-reviewer.yaml/.yml (stop walking after first match).
		if !foundYAML {
			path := filepath.Join(dir, ".code-reviewer.yaml")
			data, err := os.ReadFile(path)
			if err == nil {
				if err := c.applyRepoConfig(data); err != nil {
					return err
				}
				foundYAML = true
			} else {
				path = filepath.Join(dir, ".code-reviewer.yml")
				data, err = os.ReadFile(path)
				if err == nil {
					if err := c.applyRepoConfig(data); err != nil {
						return err
					}
					foundYAML = true
				}
			}
		}

		// Try to load REVIEW.md (only if not already found).
		if !foundReviewMD {
			path := filepath.Join(dir, "REVIEW.md")
			data, err := os.ReadFile(path)
			if err == nil {
				c.ReviewMD = strings.TrimSpace(string(data))
				foundReviewMD = true
			}
		}

		// Stop if both found, at repo root, or reached filesystem root.
		if foundYAML && foundReviewMD {
			break
		}
		if atRepoRoot {
			break // Don't walk past the repo boundary.
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break // Reached filesystem root.
		}
		dir = parent
	}
	return nil
}

func (c *Config) applyRepoConfig(data []byte) error {
	var rc repoConfig
	if err := yaml.Unmarshal(data, &rc); err != nil {
		return err
	}

	// N4: profile must NOT be settable from .code-reviewer.yaml.
	// Detect and warn if repo authors try to set it.
	var raw map[string]interface{}
	if err := yaml.Unmarshal(data, &raw); err == nil {
		if _, ok := raw["profile"]; ok {
			slog.Warn("ignoring 'profile' in .code-reviewer.yaml: profiles are controlled by CI config, not repo-level files")
		}
	}

	if rc.Model != "" {
		c.Model = rc.Model
	}
	if rc.TokenLimit > 0 {
		c.TokenLimit = rc.TokenLimit
	}
	if rc.ConfidenceFloor != 0 {
		c.ConfidenceFloor = rc.ConfidenceFloor
	}
	if rc.Temperature != nil {
		c.Temperature = rc.Temperature
	}
	if rc.UseTemperature != nil {
		c.DisableTemperature = !*rc.UseTemperature
	}
	if rc.ResponseSchema != nil {
		c.DisableResponseSchema = !*rc.ResponseSchema
	}
	if rc.ThinkingLevel != "" {
		if level, err := ParseThinkingLevel(rc.ThinkingLevel); err != nil {
			slog.Warn("ignoring invalid thinking_level in .code-reviewer.yaml", "value", rc.ThinkingLevel, "error", err)
		} else {
			c.ThinkingLevel = level
		}
	}
	if len(rc.Focus) > 0 {
		c.Focus = rc.Focus
	}
	if len(rc.ContextFiles) > 0 {
		c.ContextFiles = rc.ContextFiles
	}
	if rc.MinSeverity != "" {
		sev, err := ParseSeverity(rc.MinSeverity)
		if err != nil {
			return err
		}
		c.MinSeverity = sev
	}
	if rc.CommentMode != "" {
		c.CommentMode = CommentMode(rc.CommentMode)
	}
	if rc.CleanupMode != "" {
		c.CleanupMode = CleanupMode(rc.CleanupMode)
	}
	if rc.DismissalMode != "" {
		c.DismissalMode = DismissalMode(rc.DismissalMode)
	}
	if rc.ChunkStrategy != "" {
		c.ChunkStrategy = ChunkStrategy(rc.ChunkStrategy)
	}
	if rc.ChunkTargetTokens != 0 {
		c.ChunkTargetTokens = rc.ChunkTargetTokens
	}
	if rc.ChunkConcurrency != 0 {
		c.ChunkConcurrency = rc.ChunkConcurrency
	}
	if rc.CacheDir != "" {
		c.CacheDir = rc.CacheDir
	}
	if rc.NoCache != nil {
		c.NoCache = *rc.NoCache
	}
	if rc.CacheMaxAge != "" {
		d, err := parseDuration(rc.CacheMaxAge)
		if err != nil {
			return fmt.Errorf("invalid cache_max_age: %w", err)
		}
		c.CacheMaxAge = d
	}
	if len(rc.ExcludedPatterns) > 0 {
		c.ExcludedPatterns = rc.ExcludedPatterns
	}
	if rc.ExtraRules != "" {
		c.ExtraRules = rc.ExtraRules
	}
	if rc.OutputJSON {
		c.OutputJSON = true
	}
	if rc.SASTOutput != "" {
		c.SASTOutput = rc.SASTOutput
	}
	if rc.AuditLog != "" {
		c.AuditLog = rc.AuditLog
	}
	if rc.CustomPrompt != "" {
		c.CustomPrompt = rc.CustomPrompt
	}
	if rc.ProxyURL != "" {
		c.ProxyURL = rc.ProxyURL
	}
	if rc.MaxTokens > 0 {
		c.MaxTokens = rc.MaxTokens
	}
	if rc.MaxFiles > 0 {
		c.MaxFiles = rc.MaxFiles
	}
	if rc.ScopeAction != "" {
		c.ScopeAction = rc.ScopeAction
	}
	if rc.APIURL != "" {
		c.APIURL = rc.APIURL
	}
	if rc.Summarize {
		c.Summarize = true
	}
	if rc.SummaryUpdateDescription {
		c.SummaryUpdateDescription = true
	}
	if rc.UpdateDescription != nil {
		c.UpdateDescription = *rc.UpdateDescription
	}
	if rc.IntentReview != nil {
		c.IntentReview = *rc.IntentReview
		if !*rc.IntentReview {
			c.NoIntentReview = true // Explicit false prevents CI auto-enable.
		}
	}
	if rc.IntentChecks != nil {
		if err := rc.IntentChecks.Validate(); err != nil {
			return err
		}
		stacked := c.IntentChecks.Stacked
		c.IntentChecks = *rc.IntentChecks
		c.IntentChecks.Stacked = stacked
	}
	if rc.AutoApprove != nil {
		c.AutoApprove = *rc.AutoApprove
	}
	if rc.AutoFixRemote != nil {
		c.AutoFixRemote = *rc.AutoFixRemote
	}
	if len(rc.ReReviewTriggers) > 0 {
		c.ReReviewTriggers = rc.ReReviewTriggers
	}
	if len(rc.Rules) > 0 {
		if err := ValidateRules(rc.Rules); err != nil {
			return fmt.Errorf("invalid config: %w", err)
		}
		c.Rules = rc.Rules
	}
	if rc.PlatformConfig != "" && c.PlatformConfig == "" {
		c.PlatformConfig = rc.PlatformConfig
		c.PlatformAutoDiscovered = true
	}
	if rc.PlatformReviewMD != "" && c.PlatformReviewMD == "" {
		c.PlatformReviewMD = rc.PlatformReviewMD
		c.PlatformAutoDiscovered = true
	}
	if rc.AgentLoop != nil {
		c.AgentLoop = *rc.AgentLoop
	}
	if rc.AgentMaxIterations > 0 {
		c.AgentMaxIterations = rc.AgentMaxIterations
	}
	if rc.AgentTimeout != "" {
		d, err := time.ParseDuration(rc.AgentTimeout)
		if err != nil {
			return fmt.Errorf("invalid agent_timeout: %w", err)
		}
		c.AgentTimeout = d
	}
	if rc.AgentScope != "" {
		c.AgentScope = rc.AgentScope
	}
	return nil
}

func (c *Config) loadEnv() {
	if v := os.Getenv("REVIEW_MODEL"); v != "" {
		c.Model = v
	}
	if v := os.Getenv("REVIEW_TOKEN_LIMIT"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			slog.Warn("ignoring invalid REVIEW_TOKEN_LIMIT", "value", v, "error", err)
		} else if n <= 0 {
			slog.Warn("ignoring non-positive REVIEW_TOKEN_LIMIT", "value", n)
		} else {
			c.TokenLimit = n
		}
	}
	if v := os.Getenv("REVIEW_CONFIDENCE_FLOOR"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			slog.Warn("ignoring invalid REVIEW_CONFIDENCE_FLOOR", "value", v, "error", err)
		} else {
			c.ConfidenceFloor = n
		}
	}
	if v := os.Getenv("REVIEW_TEMPERATURE"); v != "" {
		t, err := strconv.ParseFloat(v, 64)
		if err != nil {
			slog.Warn("ignoring invalid REVIEW_TEMPERATURE", "value", v, "error", err)
		} else {
			c.Temperature = &t
		}
	}
	if v := os.Getenv("REVIEW_USE_TEMPERATURE"); v != "" {
		use, err := strconv.ParseBool(v)
		if err != nil {
			slog.Warn("ignoring invalid REVIEW_USE_TEMPERATURE", "value", v, "error", err)
		} else {
			c.DisableTemperature = !use
		}
	}
	if v := os.Getenv("REVIEW_RESPONSE_SCHEMA"); v != "" {
		use, err := strconv.ParseBool(v)
		if err != nil {
			slog.Warn("ignoring invalid REVIEW_RESPONSE_SCHEMA", "value", v, "error", err)
		} else {
			c.DisableResponseSchema = !use
		}
	}
	if v := os.Getenv("REVIEW_THINKING_LEVEL"); v != "" {
		if level, err := ParseThinkingLevel(v); err != nil {
			slog.Warn("ignoring invalid REVIEW_THINKING_LEVEL", "value", v, "error", err)
		} else {
			c.ThinkingLevel = level
		}
	}
	if v := os.Getenv("REVIEW_FOCUS"); v != "" {
		c.Focus = strings.Split(v, ",")
	}
	if v := os.Getenv("REVIEW_CONTEXT_FILES"); v != "" {
		c.ContextFiles = splitAndTrim(v)
	}
	if v := os.Getenv("REVIEW_MIN_SEVERITY"); v != "" {
		if sev, err := ParseSeverity(v); err == nil {
			c.MinSeverity = sev
		}
	}
	if v := os.Getenv("REVIEW_CACHE_DIR"); v != "" {
		c.CacheDir = v
	}
	if v := os.Getenv("REVIEW_NO_CACHE"); strings.EqualFold(v, "true") {
		c.NoCache = true
	}
	if v := os.Getenv("REVIEW_COMMENT_MODE"); v != "" {
		c.CommentMode = CommentMode(v)
	}
	if v := os.Getenv("CODE_REVIEWER_CLEANUP_MODE"); v != "" {
		c.CleanupMode = CleanupMode(v)
	}
	if v := os.Getenv("REVIEW_DISMISSAL_MODE"); v != "" {
		c.DismissalMode = DismissalMode(v)
	}
	if v := os.Getenv("CODE_REVIEWER_UPDATE_DESCRIPTION"); strings.EqualFold(v, "true") {
		c.UpdateDescription = true
	}
	if v := os.Getenv("REVIEW_CHUNK_STRATEGY"); v != "" {
		c.ChunkStrategy = ChunkStrategy(v)
	}
	if v := os.Getenv("REVIEW_CHUNK_TARGET_TOKENS"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			slog.Warn("ignoring invalid REVIEW_CHUNK_TARGET_TOKENS", "value", v, "error", err)
		} else {
			c.ChunkTargetTokens = n
		}
	}
	if v := os.Getenv("REVIEW_CHUNK_CONCURRENCY"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			slog.Warn("ignoring invalid REVIEW_CHUNK_CONCURRENCY", "value", v, "error", err)
		} else {
			c.ChunkConcurrency = n
		}
	}
	if v := os.Getenv("GOOGLE_CLOUD_PROJECT"); v != "" {
		c.GCPProject = v
	}
	if v := os.Getenv("GOOGLE_CLOUD_LOCATION"); v != "" {
		c.GCPLocation = v
	}
	if v := os.Getenv("GITLAB_TOKEN"); v != "" {
		c.GitLabToken = v
	}
	if v := os.Getenv("GITLAB_BASE_URL"); v != "" {
		c.GitLabBaseURL = v
	}
	if v := os.Getenv("EXCLUDED_PATTERNS"); v != "" {
		c.ExcludedPatterns = strings.Split(v, ",")
	}
	if v := os.Getenv("REVIEW_EXTRA_RULES"); v != "" {
		c.ExtraRules = v
	}
	if v := os.Getenv("SKIP_DRAFT_MRS"); strings.EqualFold(v, "false") {
		c.SkipDraftMRs = false
	}
	if v := os.Getenv("REVIEW_OUTPUT_JSON"); strings.EqualFold(v, "true") {
		c.OutputJSON = true
	}
	if v := os.Getenv("REVIEW_CUSTOM_PROMPT"); v != "" {
		c.CustomPrompt = v
	}
	// Respect the NO_COLOR standard (https://no-color.org/).
	if _, ok := os.LookupEnv("NO_COLOR"); ok {
		c.NoColor = true
	}
	if v := os.Getenv("SARIF_OUTPUT"); v != "" {
		c.SARIFOutput = v
	}
	if v := os.Getenv("SAST_OUTPUT"); v != "" {
		c.SASTOutput = v
	}
	if v := os.Getenv("REVIEW_AUDIT_LOG"); v != "" {
		c.AuditLog = v
	}
	if v := os.Getenv("REVIEW_MODELS"); v != "" {
		c.Models = splitAndTrim(v)
	}
	if v := os.Getenv("INCREMENTAL"); strings.EqualFold(v, "true") {
		c.Incremental = true
	}
	if v := os.Getenv("RE_REVIEW_TRIGGER"); v != "" {
		c.ReReviewTriggers = splitAndTrim(v)
	} else if v := os.Getenv("REVIEW_RE_REVIEW_TRIGGER"); v != "" {
		c.ReReviewTriggers = splitAndTrim(v)
	}
	if v := os.Getenv("REVIEW_PROXY_URL"); v != "" {
		c.ProxyURL = v
	}
	if v := os.Getenv("REVIEW_MAX_TOKENS"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			slog.Warn("ignoring invalid REVIEW_MAX_TOKENS", "value", v, "error", err)
		} else if n < 0 {
			slog.Warn("ignoring negative REVIEW_MAX_TOKENS", "value", n)
		} else {
			// 0 = unlimited (clears any YAML cap), >0 = token budget.
			c.MaxTokens = n
		}
	}
	if v := os.Getenv("REVIEW_MAX_FILES"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			slog.Warn("ignoring invalid REVIEW_MAX_FILES", "value", v, "error", err)
		} else if n < 0 {
			slog.Warn("ignoring negative REVIEW_MAX_FILES", "value", n)
		} else {
			c.MaxFiles = n
		}
	}
	if v := os.Getenv("REVIEW_SCOPE_ACTION"); v != "" {
		c.ScopeAction = v
	}
	if v := os.Getenv("REVIEW_API_URL"); v != "" {
		c.APIURL = v
	}
	if v := os.Getenv("REVIEW_API_KEY"); v != "" {
		c.APIKey = v
	}
	if v := os.Getenv("REVIEW_INTENT"); v != "" {
		c.IntentReview = strings.EqualFold(v, "true") || v == "1"
		if strings.EqualFold(v, "false") || v == "0" {
			c.NoIntentReview = true
		}
	}
	if v := os.Getenv("REVIEW_AUTO_APPROVE"); v != "" {
		if strings.EqualFold(v, "true") || v == "1" {
			c.AutoApprove = true
		} else if strings.EqualFold(v, "false") || v == "0" {
			c.AutoApprove = false
		}
	}
	if v := os.Getenv("REVIEW_AUTO_FIX_REMOTE"); v != "" {
		if strings.EqualFold(v, "true") || v == "1" {
			c.AutoFixRemote = true
		} else if strings.EqualFold(v, "false") || v == "0" {
			c.AutoFixRemote = false
		}
	}
	if v := os.Getenv("CODE_REVIEWER_PLATFORM_CONFIG"); v != "" {
		c.PlatformConfig = v
	} else if v := os.Getenv("CODE_REVIEW_PLATFORM_CONFIG"); v != "" {
		c.PlatformConfig = v
	} else if v := os.Getenv("REVIEW_PLATFORM_CONFIG"); v != "" {
		c.PlatformConfig = v
	}
	if v := os.Getenv("CODE_REVIEWER_PLATFORM_REVIEW_MD"); v != "" {
		c.PlatformReviewMD = v
	} else if v := os.Getenv("CODE_REVIEW_PLATFORM_REVIEW_MD"); v != "" {
		c.PlatformReviewMD = v
	} else if v := os.Getenv("REVIEW_PLATFORM_REVIEW_MD"); v != "" {
		c.PlatformReviewMD = v
	}
	// Profile env var (lowest priority; CLI --profile overrides in loadFlags).
	if v := os.Getenv("CODE_REVIEWER_PROFILE"); v != "" {
		c.Profile = v
	} else if v := os.Getenv("CODE_REVIEW_PROFILE"); v != "" {
		c.Profile = v
	}
	// Per-profile model overrides.
	if v := os.Getenv("CODE_REVIEW_PLATFORM_MODEL"); v != "" {
		c.PlatformModel = v
	}
	if v := os.Getenv("CODE_REVIEW_PRODUCT_MODEL"); v != "" {
		c.ProductModel = v
	}
	// Platform visibility.
	if v := os.Getenv("CODE_REVIEW_PLATFORM_VISIBILITY"); v != "" {
		c.PlatformVisibility = v
	}
}

func (c *Config) loadFlags() error {
	fs := flag.NewFlagSet("code-reviewer", flag.ContinueOnError)

	ci := fs.Bool("ci", false, "Run in GitLab CI mode (auto-detect MR from env vars)")
	diffFlag := fs.Bool("diff", false, "Review local git diff (default: against origin/HEAD)")
	files := fs.String("files", "", "Comma-separated list of files to review")

	cacheDir := fs.String("cache-dir", "", "Cache directory")
	noCache := fs.Bool("no-cache", false, "Disable caching")

	model := fs.String("model", "", "Vertex AI model ID (e.g., gemini-3.8-flash, claude-sonnet-5)")
	tokenLimit := fs.Int("token-limit", 0, "Explicit context window token limit (overrides model default)")
	confidenceFloor := fs.Int("confidence-floor", 0, "Minimum model confidence percent (1-100) required to report a finding (default 80)")
	contextFiles := fs.String("context-files", "", "Directory-scoped guidance file names to include for changed directories, comma-separated (e.g. AGENTS.md)")
	temperature := fs.Float64("temperature", 0, "Sampling temperature for review calls (0-2); unset keeps the provider default")
	responseSchema := fs.Bool("response-schema", true, "Constrain the Vertex AI Gemini review response with a JSON schema when the prompt is the built-in one; --response-schema=false omits the schema while keeping Gemini JSON MIME mode")
	useTemperature := fs.Bool("use-temperature", true, "Send a sampling temperature with model calls; --use-temperature=false sends none, so the model's own default applies")
	thinkingLevel := fs.String("thinking-level", "", "Thinking level for model calls: minimal, low, medium, high or xhigh; unset sends none")
	focus := fs.String("focus", "", "Review focus areas, comma-separated (bugs,security,performance,style,docs,all)")
	minSev := fs.String("min-severity", "", "Minimum severity to report (low, medium, high, critical)")
	commentMode := fs.String("comment-mode", "", "GitLab comment mode: notes (simple) or discussions (inline)")
	cleanupMode := fs.String("cleanup-mode", "", "How to handle previous bot comments (delete or resolve)")
	dismissalMode := fs.String("dismissal-mode", "", "What dismisses a HIGH/CRITICAL finding's thread: any (reply or resolution, default) or resolve_only")
	chunkStrategy := fs.String("chunk-strategy", "", "How to handle large diffs: fail (default) or split")
	chunkTargetTokens := fs.Int("chunk-target-tokens", 0, "With --chunk-strategy split, pack chunks to this many estimated tokens instead of 80% of the context limit (0 = 80% of the limit)")
	chunkConcurrency := fs.Int("chunk-concurrency", 0, "Review up to this many chunks at once (0 or 1 = one at a time)")
	extraRules := fs.String("extra-rules", "", "Additional review rules appended to prompt")
	platformConfig := fs.String("platform-config", "", "Path, comma-separated paths, or glob for platform YAML rules/config")
	platformReviewMD := fs.String("platform-review-md", "", "Path, comma-separated paths, or glob for platform markdown guidelines")
	dryRun := fs.Bool("dry-run", false, "Run analysis but don't post to GitLab")
	outputJSON := fs.Bool("json", false, "Output results as JSON to stdout")
	_ = fs.Bool("version", false, "Print version and exit") // Handled in main() before config.Load().
	customPrompt := fs.String("custom-prompt", "", "Path to a custom system prompt file")
	noColor := fs.Bool("no-color", false, "Disable ANSI color output")
	sarifOutput := fs.String("sarif", "", "Write SARIF 2.1.0 output to the given file path")
	sastOutput := fs.String("sast", "", "Write GitLab SAST report to the given file path")
	auditLog := fs.String("audit-log", "", "Write structured JSONL audit log to file")
	models := fs.String("models", "", "Comma-separated list of models for consensus review")
	consensusThreshold := fs.Int("consensus-threshold", 0, "Min models that must agree on a finding (default: 2)")
	incremental := fs.Bool("incremental", false, "Only review files changed in the latest push (CI mode)")
	reReviewTrigger := fs.String("re-review-trigger", "", "Comma-separated commit message triggers that force a full MR review in incremental mode")
	proxyURL := fs.String("proxy-url", "", "LLM proxy URL for observability (e.g., http://localhost:8181/proxy/google/)")
	noContext := fs.Bool("no-context", false, "Disable repo-aware context discovery")
	maxTokens := fs.Int("max-tokens", 0, "Maximum total tokens (input+output) per review (0 = unlimited)")
	maxFiles := fs.Int("max-files", 0, "Maximum files before scope warning (0 = unlimited)")
	scopeAction := fs.String("scope-action", "warn", "Action when scope exceeded: warn or fail")
	apiURL := fs.String("api-url", "", "OpenAI-compatible API endpoint (e.g., http://localhost:11434/v1)")
	apiKey := fs.String("api-key", "", "API key for HTTP provider (optional for IAM/ADC auth)")
	summarize := fs.Bool("summarize", false, "Generate MR summary instead of review")
	summaryUpdateDesc := fs.Bool("summary-update-description", false, "Update MR description with the generated summary")
	updateDesc := fs.Bool("update-description", false, "Inject review summary into MR/PR description")
	intentFlag := fs.Bool("intent", false, "Enable two-pass intent-aware review")
	noIntentFlag := fs.Bool("no-intent", false, "Disable intent-aware review (overrides CI default)")
	explain := fs.Bool("explain", false, "Explain the diff instead of reviewing it")
	fix := fs.Bool("fix", false, "Apply suggested fixes to the working tree after review")
	autoFixRemote := fs.Bool("auto-fix-remote", false, "Apply posted inline suggestions to the MR/PR source branch via the platform API (CI mode only)")
	autoApprove := fs.Bool("auto-approve", false, "Automatically approve MR/PR when review finds no issues (CI mode only)")
	profile := fs.String("profile", "", "Review profile: platform, product, or all (default: all)")
	platformModel := fs.String("platform-model", "", "Model override when --profile=platform")
	productModel := fs.String("product-model", "", "Model override when --profile=product")
	platformVisibility := fs.String("platform-visibility", "", "Platform findings visibility: public (default) or security-team-only")

	agent := fs.Bool("agent", false, "Enable agent refinement loop")
	agentIterations := fs.Int("agent-iterations", 3, "Max agent refinement iterations")
	agentTimeout := fs.Duration("agent-timeout", 3*time.Minute, "Agent loop timeout")
	agentScope := fs.String("agent-scope", "", "Findings the agent loop examines: all (default) or high_severity_only")

	if err := fs.Parse(os.Args[1:]); err != nil {
		return err
	}

	// Apply flags (only if explicitly set).
	c.CIMode = *ci
	c.DiffMode = *diffFlag
	c.DryRun = *dryRun

	if *files != "" {
		c.Files = strings.Split(*files, ",")
	}

	// The only positional argument is the optional ref after --diff. Go's flag
	// package stops at the first positional, so anything after the ref would
	// otherwise be dropped silently (for example a trailing --dry-run).
	args := fs.Args()
	if c.DiffMode && len(args) > 0 {
		c.DiffRef = args[0]
		args = args[1:]
	}
	if len(args) > 0 {
		return fmt.Errorf("unexpected argument %q: flags must come before the --diff ref (for example: --diff --dry-run origin/main)", args[0])
	}

	if *cacheDir != "" {
		c.CacheDir = *cacheDir
	}
	if *noCache {
		c.NoCache = true
	}

	if *model != "" {
		c.Model = *model
	}
	if *thinkingLevel != "" {
		level, err := ParseThinkingLevel(*thinkingLevel)
		if err != nil {
			return fmt.Errorf("invalid --thinking-level: %w", err)
		}
		c.ThinkingLevel = level
	}
	if *focus != "" {
		c.Focus = strings.Split(*focus, ",")
	}
	if *contextFiles != "" {
		c.ContextFiles = splitAndTrim(*contextFiles)
	}
	if *minSev != "" {
		sev, err := ParseSeverity(*minSev)
		if err != nil {
			return err
		}
		c.MinSeverity = sev
	}
	if *commentMode != "" {
		c.CommentMode = CommentMode(*commentMode)
	}
	if *cleanupMode != "" {
		c.CleanupMode = CleanupMode(*cleanupMode)
	}
	if *dismissalMode != "" {
		c.DismissalMode = DismissalMode(*dismissalMode)
	}
	if *chunkStrategy != "" {
		c.ChunkStrategy = ChunkStrategy(*chunkStrategy)
	}
	if *extraRules != "" {
		c.ExtraRules = *extraRules
	}
	if *platformConfig != "" {
		c.PlatformConfig = *platformConfig
	}
	if *platformReviewMD != "" {
		c.PlatformReviewMD = *platformReviewMD
	}
	if *outputJSON {
		c.OutputJSON = true
	}
	if *customPrompt != "" {
		c.CustomPrompt = *customPrompt
	}
	if *noColor {
		c.NoColor = true
	}
	if *sarifOutput != "" {
		c.SARIFOutput = *sarifOutput
	}
	if *sastOutput != "" {
		c.SASTOutput = *sastOutput
	}
	if *auditLog != "" {
		c.AuditLog = *auditLog
	}
	if *models != "" {
		c.Models = splitAndTrim(*models)
	}
	if *consensusThreshold > 0 {
		c.ConsensusThreshold = *consensusThreshold
	}
	if *incremental {
		c.Incremental = true
	}
	if *reReviewTrigger != "" {
		c.ReReviewTriggers = splitAndTrim(*reReviewTrigger)
	}
	if *proxyURL != "" {
		c.ProxyURL = *proxyURL
	}
	if *noContext {
		c.DisableContext = true
	}
	// Detect if flags with special 0-value semantics were explicitly set.
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "token-limit" {
			if *tokenLimit < 0 {
				slog.Warn("ignoring negative --token-limit", "value", *tokenLimit)
				return
			}
			c.TokenLimit = *tokenLimit
		}
		if f.Name == "chunk-target-tokens" {
			c.ChunkTargetTokens = *chunkTargetTokens
		}
		if f.Name == "chunk-concurrency" {
			c.ChunkConcurrency = *chunkConcurrency
		}
		if f.Name == "confidence-floor" {
			c.ConfidenceFloor = *confidenceFloor
		}
		if f.Name == "temperature" {
			c.Temperature = temperature
		}
		if f.Name == "use-temperature" {
			c.DisableTemperature = !*useTemperature
		}
		if f.Name == "response-schema" {
			c.DisableResponseSchema = !*responseSchema
		}
		if f.Name == "max-tokens" {
			if *maxTokens < 0 {
				slog.Warn("ignoring negative --max-tokens", "value", *maxTokens)
				return
			}
			c.MaxTokens = *maxTokens
		}
		if f.Name == "max-files" {
			if *maxFiles < 0 {
				slog.Warn("ignoring negative --max-files", "value", *maxFiles)
				return
			}
			c.MaxFiles = *maxFiles
		}
		if f.Name == "scope-action" {
			c.ScopeAction = *scopeAction
		}
	})
	if *apiURL != "" {
		c.APIURL = *apiURL
	}
	if *apiKey != "" {
		c.APIKey = *apiKey
	}
	if *summarize {
		c.Summarize = true
	}
	if *summaryUpdateDesc {
		c.SummaryUpdateDescription = true
	}
	if *updateDesc {
		c.UpdateDescription = true
	}
	if *intentFlag {
		c.IntentReview = true
	}
	if *noIntentFlag {
		c.NoIntentReview = true
	}
	if *explain {
		c.Explain = true
	}
	if *fix {
		c.Fix = true
	}
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "auto-approve" {
			c.AutoApprove = *autoApprove
		}
		if f.Name == "auto-fix-remote" {
			c.AutoFixRemote = *autoFixRemote
		}
	})
	// Profile flag: CLI is immutable — if set, env var is silently ignored.
	if *profile != "" {
		c.Profile = *profile
	}
	if *platformModel != "" {
		c.PlatformModel = *platformModel
	}
	if *productModel != "" {
		c.ProductModel = *productModel
	}
	if *platformVisibility != "" {
		c.PlatformVisibility = *platformVisibility
	}
	// Agent flags: apply only when explicitly set, so YAML defaults survive.
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "agent":
			c.AgentLoop = *agent
		case "agent-iterations":
			c.AgentMaxIterations = *agentIterations
		case "agent-timeout":
			c.AgentTimeout = *agentTimeout
		case "agent-scope":
			c.AgentScope = *agentScope
		}
	})
	// Apply agent defaults if not set by either flag or YAML.
	if c.AgentMaxIterations == 0 {
		c.AgentMaxIterations = 3
	}
	if c.AgentTimeout == 0 {
		c.AgentTimeout = 3 * time.Minute
	}
	return nil
}

func (c *Config) loadCIEnv() {
	// Auto-detect platform from CI environment unless explicitly configured.
	// Check GitLab first: CI_PROJECT_ID is specific to GitLab CI,
	// while GITHUB_ACTIONS is set for all GitHub Actions jobs (even
	// ones that test GitLab-targeting tools).
	switch {
	case c.Platform != "":
		// Platform was explicitly configured (e.g., via flag or yaml).
		switch c.Platform {
		case "github":
			c.loadGitHubCIEnv()
		case "gitlab":
			c.loadGitLabCIEnv()
		}
	case os.Getenv("CI_PROJECT_ID") != "":
		c.Platform = "gitlab"
		c.loadGitLabCIEnv()
	case os.Getenv("GITHUB_ACTIONS") == "true":
		c.Platform = "github"
		c.loadGitHubCIEnv()
	default:
		// Try GitLab env vars anyway for manual runs.
		c.loadGitLabCIEnv()
	}

	if c.CICommitMessage == "" {
		c.CICommitMessage = os.Getenv("CI_COMMIT_MESSAGE")
	}
}

func (c *Config) loadGitLabCIEnv() {
	c.CIProjectID = os.Getenv("CI_PROJECT_ID")
	c.CIMergeRequestID = os.Getenv("CI_MERGE_REQUEST_IID")
	c.CIDiffBaseSHA = os.Getenv("CI_MERGE_REQUEST_DIFF_BASE_SHA")
	c.CICommitBeforeSHA = os.Getenv("CI_COMMIT_BEFORE_SHA")
	c.CICommitMessage = os.Getenv("CI_COMMIT_MESSAGE")
	target, def := os.Getenv("CI_MERGE_REQUEST_TARGET_BRANCH_NAME"), os.Getenv("CI_DEFAULT_BRANCH")
	c.IntentChecks.Stacked = target != "" && def != "" && target != def
}

func (c *Config) loadGitHubCIEnv() {
	c.CIProjectID = os.Getenv("GITHUB_REPOSITORY") // "owner/repo"
	c.GitHubToken = os.Getenv("GITHUB_TOKEN")
	if v := os.Getenv("GITHUB_API_URL"); v != "" {
		c.GitHubBaseURL = v // GitHub Enterprise support.
	}
	if v := os.Getenv("CI_COMMIT_MESSAGE"); v != "" {
		c.CICommitMessage = v
	} else if eventPath := os.Getenv("GITHUB_EVENT_PATH"); eventPath != "" {
		if data, err := os.ReadFile(eventPath); err == nil {
			var evt struct {
				HeadCommit struct {
					Message string `json:"message"`
				} `json:"head_commit"`
			}
			if err := json.Unmarshal(data, &evt); err == nil && evt.HeadCommit.Message != "" {
				c.CICommitMessage = evt.HeadCommit.Message
			}
		}
	}

	c.IntentChecks.Stacked = githubStackedPR(os.Getenv("GITHUB_BASE_REF"), os.Getenv("GITHUB_EVENT_PATH"))

	// Parse PR number from GITHUB_REF (e.g., "refs/pull/42/merge").
	if ref := os.Getenv("GITHUB_REF"); ref != "" {
		parts := strings.Split(ref, "/")
		if len(parts) >= 3 && parts[1] == "pull" {
			c.CIMergeRequestID = parts[2]
		}
	}
}

// githubStackedPR reports whether the pull request base differs from the
// repository default branch recorded in the Actions event payload.
func githubStackedPR(baseRef, eventPath string) bool {
	if baseRef == "" || eventPath == "" {
		return false
	}
	data, err := os.ReadFile(eventPath)
	if err != nil {
		return false
	}
	var evt struct {
		Repository struct {
			DefaultBranch string `json:"default_branch"`
		} `json:"repository"`
	}
	if err := json.Unmarshal(data, &evt); err != nil {
		return false
	}
	def := evt.Repository.DefaultBranch
	return def != "" && baseRef != def
}

// ThinkingLevels lists the accepted thinking-level values, lowest first.
var ThinkingLevels = []string{"minimal", "low", "medium", "high", "xhigh"}

// ParseThinkingLevel normalizes a thinking level to lower case and checks it
// against ThinkingLevels.
func ParseThinkingLevel(s string) (string, error) {
	level := strings.ToLower(strings.TrimSpace(s))
	for _, valid := range ThinkingLevels {
		if level == valid {
			return level, nil
		}
	}
	return "", fmt.Errorf("unknown thinking level %q: must be one of %s", s, strings.Join(ThinkingLevels, ", "))
}

func (c *Config) validate() error {
	if c.ConfidenceFloor < 0 || c.ConfidenceFloor > 100 {
		return &ConfigError{Err: fmt.Errorf("invalid confidence floor %d: must be between 1 and 100", c.ConfidenceFloor)}
	}
	if c.Temperature != nil && (*c.Temperature < 0 || *c.Temperature > 2) {
		return &ConfigError{Err: fmt.Errorf("invalid temperature %v: must be between 0 and 2", *c.Temperature)}
	}
	if c.DisableTemperature && c.Temperature != nil {
		return &ConfigError{Err: fmt.Errorf("temperature %v conflicts with use_temperature: false; remove one of them", *c.Temperature)}
	}

	// Normalize and validate profile.
	if c.Profile == "" {
		c.Profile = "all"
	}
	switch c.Profile {
	case "platform", "product", "all":
		// Valid.
	default:
		return &ConfigError{Err: fmt.Errorf("invalid --profile %q: must be platform, product, or all", c.Profile)}
	}

	for _, name := range c.ContextFiles {
		if name == "." || name == ".." || strings.ContainsAny(name, `/\`) {
			return &ConfigError{Err: fmt.Errorf("invalid context_files entry %q: must be a plain file name such as AGENTS.md", name)}
		}
	}

	// Fail-closed: platform profile requires platform governance config (N2).
	if c.Profile == "platform" {
		if c.PlatformConfig == "" && !c.PlatformAutoDiscovered {
			return &ConfigError{Err: fmt.Errorf(
				"--profile platform requires platform governance config; " +
					"set --platform-config, CODE_REVIEW_PLATFORM_CONFIG, or place rules in .platform/")}
		}
		if len(c.PlatformRules) == 0 && c.PlatformReviewMDContent == "" {
			return &ConfigError{Err: fmt.Errorf(
				"--profile platform loaded 0 rules and 0 guidelines from %s; "+
					"refusing to silently pass (fail-closed)", c.PlatformConfig)}
		}
	}

	if c.AgentScope == "" {
		c.AgentScope = "all"
	}
	switch c.AgentScope {
	case "all", "high_severity_only":
		// Valid.
	default:
		return &ConfigError{Err: fmt.Errorf("invalid agent scope %q: must be all or high_severity_only", c.AgentScope)}
	}

	// Validate platform visibility.
	if c.PlatformVisibility == "" {
		c.PlatformVisibility = "public"
	}
	switch c.PlatformVisibility {
	case "public", "security-team-only":
		// Valid.
	default:
		return &ConfigError{Err: fmt.Errorf("invalid --platform-visibility %q: must be public or security-team-only", c.PlatformVisibility)}
	}

	// Apply per-profile model override: swap cfg.Model so the rest of the
	// pipeline (provider creation, audit log, startup log) uses the right model.
	if effective := c.EffectiveModel(); effective != c.Model {
		slog.Info("per-profile model override", "profile", c.Profile, "base_model", c.Model, "effective_model", effective)
		c.Model = effective
	}

	// Must specify exactly one input mode.
	modes := 0
	if c.CIMode {
		modes++
	}
	if c.DiffMode {
		modes++
	}
	if len(c.Files) > 0 {
		modes++
	}
	if modes == 0 {
		return fmt.Errorf("must specify one of: --ci, --diff, or --files")
	}
	if modes > 1 {
		return fmt.Errorf("only one input mode allowed (--ci, --diff, or --files)")
	}

	// CI mode requires MR/PR context.
	if c.CIMode {
		if c.CIProjectID == "" || c.CIMergeRequestID == "" {
			if c.Platform == "github" {
				return fmt.Errorf("CI mode requires GITHUB_REPOSITORY and a pull_request event\n\n" +
					"Ensure your workflow uses: on: pull_request\n" +
					"GITHUB_REF must match refs/pull/<number>/merge")
			}
			return fmt.Errorf("CI mode requires CI_PROJECT_ID and CI_MERGE_REQUEST_IID env vars\n\n" +
				"These are set automatically when running in a GitLab MR pipeline.\n" +
				"If running locally, use --diff instead of --ci")
		}

		switch c.Platform {
		case "github":
			if c.GitHubToken == "" && !c.DryRun {
				return fmt.Errorf("CI mode on GitHub requires GITHUB_TOKEN env var\n\n" +
					"Add 'permissions: pull-requests: write' to your workflow")
			}
		default: // gitlab
			// Validate GitLab URL scheme to prevent token leakage over plain HTTP.
			if !strings.HasPrefix(c.GitLabBaseURL, "https://") {
				if os.Getenv("CODE_REVIEWER_ALLOW_INSECURE") != "true" {
					return fmt.Errorf("GITLAB_BASE_URL must use HTTPS to protect tokens\n\n"+
						"Current URL: %s\n"+
						"Set CODE_REVIEWER_ALLOW_INSECURE=true to override (not recommended)",
						c.GitLabBaseURL)
				}
			}
			if c.GitLabToken == "" && !c.DryRun {
				return fmt.Errorf("CI mode requires GITLAB_TOKEN env var\n\n" +
					"Options:\n" +
					"  CI_JOB_TOKEN:  Add 'GITLAB_TOKEN: $CI_JOB_TOKEN' to your job variables\n" +
					"  Access Token:  Create a Project Access Token with api scope")
			}
		}
	}

	// GCP project required for Vertex AI model calls, but not for HTTP provider.
	if c.GCPProject == "" && c.APIURL == "" {
		return fmt.Errorf("GOOGLE_CLOUD_PROJECT is required for Vertex AI, or use --api-url for an OpenAI-compatible endpoint")
	}

	// Validate comment mode.
	if c.CommentMode != CommentModeNotes && c.CommentMode != CommentModeDiscussions {
		return fmt.Errorf("invalid comment-mode: %q (valid: notes, discussions)", c.CommentMode)
	}

	// Validate cleanup mode.
	if c.CleanupMode != CleanupModeDelete && c.CleanupMode != CleanupModeResolve {
		return fmt.Errorf("invalid cleanup-mode: %q (valid: delete, resolve)", c.CleanupMode)
	}

	// Validate dismissal mode.
	if c.DismissalMode != "" && c.DismissalMode != DismissalModeAny && c.DismissalMode != DismissalModeResolveOnly {
		return fmt.Errorf("invalid dismissal-mode: %q (valid: any, resolve_only)", c.DismissalMode)
	}

	// Validate chunk strategy.
	if c.ChunkStrategy != ChunkStrategyFail && c.ChunkStrategy != ChunkStrategySplit {
		return fmt.Errorf("invalid chunk-strategy: %q (valid: fail, split)", c.ChunkStrategy)
	}
	if c.ChunkTargetTokens < 0 {
		return fmt.Errorf("invalid chunk-target-tokens: %d (must be 0 or greater)", c.ChunkTargetTokens)
	}
	if c.ChunkTargetTokens > 0 && c.ChunkStrategy != ChunkStrategySplit {
		return fmt.Errorf("chunk-target-tokens requires chunk-strategy split")
	}
	if c.ChunkConcurrency < 0 {
		return fmt.Errorf("invalid chunk-concurrency: %d (must be 0 or greater)", c.ChunkConcurrency)
	}

	// Summarize mode is single-model only.
	if c.Summarize && len(c.Models) > 0 {
		return fmt.Errorf("--summarize cannot be used with --models (multi-model consensus); use --model instead")
	}

	if c.IntentReview && c.Summarize {
		return fmt.Errorf("--intent and --summarize are mutually exclusive; intent review includes summarization")
	}

	if c.Explain && c.Summarize {
		return fmt.Errorf("--explain and --summarize are mutually exclusive")
	}
	if c.Explain && c.IntentReview {
		return fmt.Errorf("--explain and --intent are mutually exclusive")
	}

	if c.Fix && !c.DiffMode {
		return fmt.Errorf("--fix requires --diff mode (cannot modify files from CI)")
	}
	if c.Fix && c.Explain {
		return fmt.Errorf("--fix and --explain are mutually exclusive")
	}
	if c.Fix && c.Summarize {
		return fmt.Errorf("--fix and --summarize are mutually exclusive")
	}
	if c.AutoApprove && !c.CIMode {
		return fmt.Errorf("--auto-approve requires --ci mode")
	}
	if c.AutoApprove && c.DryRun {
		return fmt.Errorf("--auto-approve cannot be used with --dry-run")
	}
	if c.AutoFixRemote && !c.CIMode {
		return fmt.Errorf("--auto-fix-remote requires --ci mode")
	}
	if c.AutoFixRemote && c.DryRun {
		return fmt.Errorf("--auto-fix-remote cannot be used with --dry-run")
	}
	if c.AutoFixRemote && c.CommentMode != CommentModeDiscussions {
		return fmt.Errorf("--auto-fix-remote requires --comment-mode discussions")
	}
	if c.AutoFixRemote && c.Explain {
		return fmt.Errorf("--auto-fix-remote and --explain are mutually exclusive")
	}
	if c.AutoFixRemote && c.Summarize {
		return fmt.Errorf("--auto-fix-remote and --summarize are mutually exclusive")
	}

	return nil
}

// Mode returns a human-readable string describing the input mode.
func (c *Config) Mode() string {
	switch {
	case c.CIMode:
		return "ci"
	case c.DiffMode:
		return "diff"
	case len(c.Files) > 0:
		return "files"
	default:
		return "unknown"
	}
}

// splitAndTrim splits a comma-separated string, trims whitespace, and drops empty entries.
func splitAndTrim(s string) []string {
	var result []string
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		if part != "" {
			result = append(result, part)
		}
	}
	return result
}

func parseDuration(s string) (time.Duration, error) {
	if strings.HasSuffix(s, "d") {
		daysStr := strings.TrimSuffix(s, "d")
		days, err := strconv.Atoi(daysStr)
		if err != nil {
			return 0, fmt.Errorf("invalid days format: %s", s)
		}
		return time.Duration(days) * 24 * time.Hour, nil
	}
	return time.ParseDuration(s)
}

type platformConfigFile struct {
	MinSeverity string `yaml:"min_severity"`
	Rules       []Rule `yaml:"rules"`
}

func expandPaths(pattern string) ([]string, error) {
	var files []string
	seen := make(map[string]bool)

	parts := strings.Split(pattern, ",")
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}

		var matches []string
		if strings.ContainsAny(part, "*?[]") {
			var err error
			matches, err = filepath.Glob(part)
			if err != nil {
				return nil, fmt.Errorf("invalid glob pattern %q: %w", part, err)
			}
			if len(matches) == 0 {
				return nil, fmt.Errorf("glob pattern matched no files: %s", part)
			}
		} else {
			if _, err := os.Stat(part); err == nil {
				matches = []string{part}
			} else {
				return nil, fmt.Errorf("file not found: %s", part)
			}
		}

		// Sort lexicographically for deterministic ordering across OSes
		sort.Strings(matches)

		for _, m := range matches {
			clean := filepath.Clean(m)
			if !seen[clean] {
				seen[clean] = true
				files = append(files, clean)
			}
		}
	}
	return files, nil
}

func (c *Config) autoDiscoverPlatformFiles() {
	dir, err := os.Getwd()
	if err != nil {
		return
	}

	for {
		gitDir := filepath.Join(dir, ".git")
		_, gitErr := os.Stat(gitDir)
		atRepoRoot := gitErr == nil

		if c.PlatformConfig == "" {
			pYAML := filepath.Join(dir, ".code-reviewer.platform.yaml")
			if _, err := os.Stat(pYAML); err == nil {
				c.PlatformConfig = pYAML
				c.PlatformAutoDiscovered = true
			} else {
				pYML := filepath.Join(dir, ".code-reviewer.platform.yml")
				if _, err := os.Stat(pYML); err == nil {
					c.PlatformConfig = pYML
					c.PlatformAutoDiscovered = true
				}
			}
		}

		if c.PlatformReviewMD == "" {
			pMD := filepath.Join(dir, "PLATFORM_REVIEW.md")
			if _, err := os.Stat(pMD); err == nil {
				c.PlatformReviewMD = pMD
				c.PlatformAutoDiscovered = true
			}
		}

		if (c.PlatformConfig != "" && c.PlatformReviewMD != "") || atRepoRoot {
			break
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
}

// readGitFileFromRef reads a file from a git ref (e.g. base commit SHA).
func readGitFileFromRef(ref, path string) ([]byte, error) {
	if strings.HasPrefix(ref, "-") {
		return nil, fmt.Errorf("invalid git ref: %s", ref)
	}
	relPath := path
	if cwd, err := os.Getwd(); err == nil {
		if rel, err := filepath.Rel(cwd, path); err == nil && !strings.HasPrefix(rel, "..") {
			relPath = rel
		}
	}
	cmd := exec.Command("git", "show", fmt.Sprintf("%s:%s", ref, filepath.ToSlash(relPath)))
	return cmd.Output()
}

func (c *Config) loadPlatformConfig() error {
	if c.PlatformRuleFileHashes == nil {
		c.PlatformRuleFileHashes = make(map[string]string)
	}

	// Auto-discover in repo if not explicitly set by flag or env
	c.autoDiscoverPlatformFiles()

	// In CI mode, if platform files were auto-discovered from the repo,
	// ensure we have a trusted base ref to prevent contributor branch tampering.
	if c.PlatformAutoDiscovered && c.CIMode {
		if c.CIDiffBaseSHA == "" {
			slog.Warn("CI mode active but CIDiffBaseSHA is empty; ignoring unverified auto-discovered platform files")
			c.PlatformConfig = ""
			c.PlatformReviewMD = ""
			c.PlatformAutoDiscovered = false
			return nil
		}
	}

	ruleSource := "platform"
	if c.PlatformAutoDiscovered {
		ruleSource = "repo"
	}

	if c.PlatformConfig != "" {
		files, err := expandPaths(c.PlatformConfig)
		if err != nil {
			return err
		}

		seenRuleNames := make(map[string]bool)
		for _, f := range files {
			var data []byte
			if c.PlatformAutoDiscovered && c.CIMode {
				var err error
				data, err = readGitFileFromRef(c.CIDiffBaseSHA, f)
				if err != nil {
					slog.Warn("auto-discovered platform file not found in trusted base ref, skipping", "file", f, "ref", c.CIDiffBaseSHA)
					continue
				}
			} else {
				var err error
				data, err = os.ReadFile(f)
				if err != nil {
					return fmt.Errorf("reading platform config %q: %w", f, err)
				}
			}

			hash := sha256.Sum256(data)
			c.PlatformRuleFileHashes[filepath.Base(f)] = hex.EncodeToString(hash[:])

			var pcf platformConfigFile
			if err := yaml.Unmarshal(data, &pcf); err == nil && (len(pcf.Rules) > 0 || pcf.MinSeverity != "") {
				if pcf.MinSeverity != "" && ruleSource == "platform" {
					sev, err := ParseSeverity(pcf.MinSeverity)
					if err != nil {
						return fmt.Errorf("platform config %q: invalid min_severity: %w", f, err)
					}
					if c.PlatformMinSeverity == nil || sev > *c.PlatformMinSeverity {
						c.PlatformMinSeverity = &sev
					}
				}
				for _, r := range pcf.Rules {
					r.Source = ruleSource
					r.SourceFile = filepath.Base(f)
					if err := r.Validate(); err != nil {
						return fmt.Errorf("platform config %q rule %q: %w", f, r.Name, err)
					}
					if seenRuleNames[r.Name] {
						return fmt.Errorf("duplicate rule name %q in %q", r.Name, f)
					}
					seenRuleNames[r.Name] = true
					if ruleSource == "platform" {
						c.PlatformRules = append(c.PlatformRules, r)
					} else {
						c.Rules = append(c.Rules, r)
					}
				}
			} else {
				// Try unmarshaling as []Rule directly
				var rawRules []Rule
				if err := yaml.Unmarshal(data, &rawRules); err == nil && len(rawRules) > 0 {
					for _, r := range rawRules {
						r.Source = ruleSource
						r.SourceFile = filepath.Base(f)
						if err := r.Validate(); err != nil {
							return fmt.Errorf("platform config %q rule %q: %w", f, r.Name, err)
						}
						if seenRuleNames[r.Name] {
							return fmt.Errorf("duplicate rule name %q in %q", r.Name, f)
						}
						seenRuleNames[r.Name] = true
						if ruleSource == "platform" {
							c.PlatformRules = append(c.PlatformRules, r)
						} else {
							c.Rules = append(c.Rules, r)
						}
					}
				} else if len(data) > 0 && strings.TrimSpace(string(data)) != "" {
					return fmt.Errorf("platform config %q: invalid format or empty rules", f)
				}
			}
		}
	}

	if c.PlatformReviewMD != "" {
		files, err := expandPaths(c.PlatformReviewMD)
		if err != nil {
			return err
		}

		var sb strings.Builder
		for _, f := range files {
			var data []byte
			if c.PlatformAutoDiscovered && c.CIMode {
				var err error
				data, err = readGitFileFromRef(c.CIDiffBaseSHA, f)
				if err != nil {
					slog.Warn("auto-discovered platform review markdown not found in trusted base ref, skipping", "file", f, "ref", c.CIDiffBaseSHA)
					continue
				}
			} else {
				var err error
				data, err = os.ReadFile(f)
				if err != nil {
					return fmt.Errorf("reading platform review markdown %q: %w", f, err)
				}
			}
			hash := sha256.Sum256(data)
			c.PlatformRuleFileHashes[filepath.Base(f)] = hex.EncodeToString(hash[:])

			trimmed := strings.TrimSpace(string(data))
			if trimmed != "" {
				if len(files) > 1 {
					fmt.Fprintf(&sb, "### Platform Policy (%s)\n\n%s\n\n", filepath.Base(f), trimmed)
				} else {
					sb.WriteString(trimmed)
					sb.WriteString("\n\n")
				}
			}
		}
		if c.PlatformAutoDiscovered {
			discoveredMD := strings.TrimSpace(sb.String())
			if discoveredMD != "" {
				// Store as platform content for fail-closed validation.
				c.PlatformReviewMDContent = discoveredMD
				if c.ReviewMD == "" {
					c.ReviewMD = discoveredMD
				} else {
					c.ReviewMD = c.ReviewMD + "\n\n" + discoveredMD
				}
			}
		} else {
			c.PlatformReviewMDContent = strings.TrimSpace(sb.String())
		}
	}

	// Enforce Monotonic Severity Floor:
	// If platform specified a minimum severity, repo cannot set a looser threshold
	if c.PlatformMinSeverity != nil {
		if c.MinSeverity > *c.PlatformMinSeverity {
			slog.Warn("repo min_severity is looser than platform floor; clamping to platform floor",
				"repo_min_severity", c.MinSeverity.String(),
				"platform_floor", c.PlatformMinSeverity.String())
			c.MinSeverity = *c.PlatformMinSeverity
		}
	}

	// Compose rules: Platform rules are prepended so they take precedence.
	if len(c.PlatformRules) > 0 {
		var mergedRules []Rule
		mergedRules = append(mergedRules, c.PlatformRules...)
		platformNames := make(map[string]bool)
		for _, pr := range c.PlatformRules {
			platformNames[pr.Name] = true
		}

		for _, rr := range c.Rules {
			if platformNames[rr.Name] {
				slog.Warn("ignoring repo rule that conflicts with mandatory platform rule", "rule", rr.Name)
				continue
			}
			rr.Source = "repo"
			mergedRules = append(mergedRules, rr)
		}
		c.Rules = mergedRules
	}

	return nil
}
