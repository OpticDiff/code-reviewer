package config

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"testing/quick"

	"github.com/OpticDiff/code-reviewer/internal/model"
)

// TestParseSeverity_AllLevels is a table-driven test covering all valid
// severity strings (including case variations) plus invalid input.
func TestParseSeverity_AllLevels(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		input   string
		want    Severity
		wantErr bool
	}{
		{name: "low", input: "low", want: SeverityLow},
		{name: "LOW", input: "LOW", want: SeverityLow},
		{name: "Low", input: "Low", want: SeverityLow},
		{name: "medium", input: "medium", want: SeverityMedium},
		{name: "MEDIUM", input: "MEDIUM", want: SeverityMedium},
		{name: "high", input: "high", want: SeverityHigh},
		{name: "HIGH", input: "HIGH", want: SeverityHigh},
		{name: "critical", input: "critical", want: SeverityCritical},
		{name: "CRITICAL", input: "CRITICAL", want: SeverityCritical},
		{name: "with_whitespace", input: "  high  ", want: SeverityHigh},
		{name: "invalid", input: "urgent", want: SeverityLow, wantErr: true},
		{name: "empty", input: "", want: SeverityLow, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := ParseSeverity(tt.input)
			if (err != nil) != tt.wantErr {
				t.Fatalf("ParseSeverity(%q) error = %v, wantErr %v", tt.input, err, tt.wantErr)
			}
			if got != tt.want {
				t.Errorf("ParseSeverity(%q) = %v, want %v", tt.input, got, tt.want)
			}
		})
	}
}

// TestSeverity_String verifies String() for every Severity constant and an
// unknown value.
func TestSeverity_String(t *testing.T) {
	t.Parallel()

	tests := []struct {
		sev  Severity
		want string
	}{
		{SeverityLow, "LOW"},
		{SeverityMedium, "MEDIUM"},
		{SeverityHigh, "HIGH"},
		{SeverityCritical, "CRITICAL"},
		{Severity(99), "UNKNOWN"},
	}

	for _, tt := range tests {
		t.Run(tt.want, func(t *testing.T) {
			t.Parallel()
			if got := tt.sev.String(); got != tt.want {
				t.Errorf("Severity(%d).String() = %q, want %q", tt.sev, got, tt.want)
			}
		})
	}
}

// TestLoad_Defaults verifies that Load() with minimal env (GOOGLE_CLOUD_PROJECT
// set and --diff flag) produces the expected default configuration.
func TestLoad_Defaults(t *testing.T) {
	oldArgs := os.Args
	defer func() { os.Args = oldArgs }()
	os.Args = []string{"code-reviewer", "--diff"}

	t.Setenv("GOOGLE_CLOUD_PROJECT", "test-project")

	// Clear env vars that could interfere.
	t.Setenv("REVIEW_MODEL", "")
	t.Setenv("REVIEW_FOCUS", "")
	t.Setenv("REVIEW_MIN_SEVERITY", "")
	t.Setenv("REVIEW_COMMENT_MODE", "")
	t.Setenv("REVIEW_CHUNK_STRATEGY", "")
	t.Setenv("REVIEW_OUTPUT_JSON", "")
	t.Setenv("GITLAB_BASE_URL", "")
	t.Setenv("SKIP_DRAFT_MRS", "")
	t.Setenv("EXCLUDED_PATTERNS", "")
	t.Setenv("REVIEW_EXTRA_RULES", "")
	t.Setenv("RE_REVIEW_TRIGGER", "")
	t.Setenv("REVIEW_RE_REVIEW_TRIGGER", "")
	t.Setenv("REVIEW_TOKEN_LIMIT", "")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() unexpected error: %v", err)
	}

	if cfg.Model != "gemini-3.8-flash" {
		t.Errorf("Model = %q, want %q", cfg.Model, "gemini-3.8-flash")
	}
	if cfg.GCPLocation != "global" {
		t.Errorf("GCPLocation = %q, want %q", cfg.GCPLocation, "global")
	}
	if len(cfg.Focus) != 1 || cfg.Focus[0] != "all" {
		t.Errorf("Focus = %v, want [all]", cfg.Focus)
	}
	if cfg.MinSeverity != SeverityLow {
		t.Errorf("MinSeverity = %v, want SeverityLow", cfg.MinSeverity)
	}
	if cfg.CommentMode != CommentModeNotes {
		t.Errorf("CommentMode = %q, want %q", cfg.CommentMode, CommentModeNotes)
	}
	if cfg.ChunkStrategy != ChunkStrategyFail {
		t.Errorf("ChunkStrategy = %q, want %q", cfg.ChunkStrategy, ChunkStrategyFail)
	}
	if !cfg.SkipDraftMRs {
		t.Error("SkipDraftMRs = false, want true")
	}
	if cfg.GitLabBaseURL != "https://gitlab.com" {
		t.Errorf("GitLabBaseURL = %q, want %q", cfg.GitLabBaseURL, "https://gitlab.com")
	}
	if !cfg.DiffMode {
		t.Error("DiffMode = false, want true")
	}
	if cfg.GCPProject != "test-project" {
		t.Errorf("GCPProject = %q, want %q", cfg.GCPProject, "test-project")
	}
	if cfg.TokenLimit != 0 {
		t.Errorf("TokenLimit = %d, want 0", cfg.TokenLimit)
	}
	wantTriggers := []string{"[re-review]", "[full-review]"}
	if len(cfg.ReReviewTriggers) != len(wantTriggers) {
		t.Errorf("ReReviewTriggers = %v, want %v", cfg.ReReviewTriggers, wantTriggers)
	} else {
		for i := range wantTriggers {
			if cfg.ReReviewTriggers[i] != wantTriggers[i] {
				t.Errorf("ReReviewTriggers[%d] = %q, want %q", i, cfg.ReReviewTriggers[i], wantTriggers[i])
			}
		}
	}
}

// TestLoad_EnvOverrides sets REVIEW_* env vars and verifies they override
// defaults.
func TestLoad_EnvOverrides(t *testing.T) {
	oldArgs := os.Args
	defer func() { os.Args = oldArgs }()
	os.Args = []string{"code-reviewer", "--diff"}

	t.Setenv("GOOGLE_CLOUD_PROJECT", "test-project")
	t.Setenv("REVIEW_MODEL", "claude-sonnet-4")
	t.Setenv("REVIEW_FOCUS", "bugs,security")
	t.Setenv("REVIEW_MIN_SEVERITY", "high")
	t.Setenv("REVIEW_OUTPUT_JSON", "true")
	t.Setenv("REVIEW_TOKEN_LIMIT", "500000")
	t.Setenv("RE_REVIEW_TRIGGER", "[custom-trigger],[another-trigger]")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() unexpected error: %v", err)
	}

	if cfg.Model != "claude-sonnet-4" {
		t.Errorf("Model = %q, want %q", cfg.Model, "claude-sonnet-4")
	}
	if cfg.TokenLimit != 500000 {
		t.Errorf("TokenLimit = %d, want 500000", cfg.TokenLimit)
	}
	if len(cfg.Focus) != 2 || cfg.Focus[0] != "bugs" || cfg.Focus[1] != "security" {
		t.Errorf("Focus = %v, want [bugs security]", cfg.Focus)
	}
	if cfg.MinSeverity != SeverityHigh {
		t.Errorf("MinSeverity = %v, want SeverityHigh", cfg.MinSeverity)
	}
	if !cfg.OutputJSON {
		t.Error("OutputJSON = false, want true")
	}
	wantTriggers := []string{"[custom-trigger]", "[another-trigger]"}
	if len(cfg.ReReviewTriggers) != len(wantTriggers) {
		t.Errorf("ReReviewTriggers = %v, want %v", cfg.ReReviewTriggers, wantTriggers)
	} else {
		for i := range wantTriggers {
			if cfg.ReReviewTriggers[i] != wantTriggers[i] {
				t.Errorf("ReReviewTriggers[%d] = %q, want %q", i, cfg.ReReviewTriggers[i], wantTriggers[i])
			}
		}
	}
}

// TestLoad_FlagOverrides verifies that CLI flags override both defaults and env
// vars.
func TestLoad_FlagOverrides(t *testing.T) {
	oldArgs := os.Args
	defer func() { os.Args = oldArgs }()
	os.Args = []string{
		"code-reviewer",
		"--diff",
		"--model", "gemini-2.5-pro",
		"--focus", "performance,docs",
		"--min-severity", "critical",
		"--token-limit", "750000",
		"--json",
		"--re-review-trigger", "[flag-trigger],[flag-trigger-2]",
	}

	// Set env vars that should be overridden by flags.
	t.Setenv("GOOGLE_CLOUD_PROJECT", "test-project")
	t.Setenv("REVIEW_MODEL", "env-model-should-be-overridden")
	t.Setenv("REVIEW_TOKEN_LIMIT", "500000") // Should be overridden by flag.
	t.Setenv("REVIEW_FOCUS", "env-focus-should-be-overridden")
	t.Setenv("REVIEW_MIN_SEVERITY", "low")
	t.Setenv("RE_REVIEW_TRIGGER", "env-trigger-should-be-overridden")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() unexpected error: %v", err)
	}

	if cfg.Model != "gemini-2.5-pro" {
		t.Errorf("Model = %q, want %q (flag should override env)", cfg.Model, "gemini-2.5-pro")
	}
	if cfg.TokenLimit != 750000 {
		t.Errorf("TokenLimit = %d, want 750000 (flag should override env)", cfg.TokenLimit)
	}
	if len(cfg.Focus) != 2 || cfg.Focus[0] != "performance" || cfg.Focus[1] != "docs" {
		t.Errorf("Focus = %v, want [performance docs]", cfg.Focus)
	}
	if cfg.MinSeverity != SeverityCritical {
		t.Errorf("MinSeverity = %v, want SeverityCritical", cfg.MinSeverity)
	}
	if !cfg.OutputJSON {
		t.Error("OutputJSON = false, want true")
	}
	wantTriggers := []string{"[flag-trigger]", "[flag-trigger-2]"}
	if len(cfg.ReReviewTriggers) != len(wantTriggers) {
		t.Errorf("ReReviewTriggers = %v, want %v", cfg.ReReviewTriggers, wantTriggers)
	} else {
		for i := range wantTriggers {
			if cfg.ReReviewTriggers[i] != wantTriggers[i] {
				t.Errorf("ReReviewTriggers[%d] = %q, want %q", i, cfg.ReReviewTriggers[i], wantTriggers[i])
			}
		}
	}
}

// TestLoad_ValidationErrors is a table-driven test for all validation error
// scenarios.
func TestLoad_ValidationErrors(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		env     map[string]string
		wantSub string // substring expected in error message
	}{
		{
			name:    "no_input_mode",
			args:    []string{"code-reviewer"},
			env:     map[string]string{"GOOGLE_CLOUD_PROJECT": "p"},
			wantSub: "must specify one of",
		},
		{
			name:    "conflicting_modes_ci_and_diff",
			args:    []string{"code-reviewer", "--ci", "--diff"},
			env:     map[string]string{"GOOGLE_CLOUD_PROJECT": "p", "CI_PROJECT_ID": "1", "CI_MERGE_REQUEST_IID": "10", "GITLAB_TOKEN": "tok"},
			wantSub: "only one input mode allowed",
		},
		{
			name:    "ci_without_project_id",
			args:    []string{"code-reviewer", "--ci"},
			env:     map[string]string{"GOOGLE_CLOUD_PROJECT": "p", "CI_PROJECT_ID": "", "CI_MERGE_REQUEST_IID": "", "GITLAB_TOKEN": "tok", "GITHUB_ACTIONS": ""},
			wantSub: "CI_PROJECT_ID",
		},
		{
			name:    "ci_without_gitlab_token",
			args:    []string{"code-reviewer", "--ci"},
			env:     map[string]string{"GOOGLE_CLOUD_PROJECT": "p", "CI_PROJECT_ID": "1", "CI_MERGE_REQUEST_IID": "10", "GITLAB_TOKEN": ""},
			wantSub: "GITLAB_TOKEN",
		},
		{
			name:    "missing_gcp_project",
			args:    []string{"code-reviewer", "--diff"},
			env:     map[string]string{"GOOGLE_CLOUD_PROJECT": ""},
			wantSub: "GOOGLE_CLOUD_PROJECT",
		},
		{
			name:    "invalid_comment_mode",
			args:    []string{"code-reviewer", "--diff", "--comment-mode", "invalid"},
			env:     map[string]string{"GOOGLE_CLOUD_PROJECT": "test-project"},
			wantSub: "invalid comment-mode",
		},
		{
			name:    "invalid_chunk_strategy",
			args:    []string{"code-reviewer", "--diff", "--chunk-strategy", "bogus"},
			env:     map[string]string{"GOOGLE_CLOUD_PROJECT": "test-project"},
			wantSub: "invalid chunk-strategy",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			oldArgs := os.Args
			defer func() { os.Args = oldArgs }()
			os.Args = tt.args

			for k, v := range tt.env {
				t.Setenv(k, v)
			}

			_, err := Load()
			if err == nil {
				t.Fatal("Load() expected error, got nil")
			}
			if got := err.Error(); !contains(got, tt.wantSub) {
				t.Errorf("error = %q, want substring %q", got, tt.wantSub)
			}
		})
	}
}

// TestLoad_HTTPSValidation ensures CI mode rejects http:// URLs and that
// CODE_REVIEWER_ALLOW_INSECURE=true overrides this.
func TestLoad_HTTPSValidation(t *testing.T) {
	t.Run("http_rejected", func(t *testing.T) {
		oldArgs := os.Args
		defer func() { os.Args = oldArgs }()
		os.Args = []string{"code-reviewer", "--ci"}

		t.Setenv("GOOGLE_CLOUD_PROJECT", "p")
		t.Setenv("CI_PROJECT_ID", "1")
		t.Setenv("CI_MERGE_REQUEST_IID", "10")
		t.Setenv("GITLAB_TOKEN", "tok")
		t.Setenv("GITLAB_BASE_URL", "http://gitlab.internal")
		t.Setenv("CODE_REVIEWER_ALLOW_INSECURE", "")

		_, err := Load()
		if err == nil {
			t.Fatal("Load() expected HTTPS error, got nil")
		}
		if got := err.Error(); !contains(got, "HTTPS") {
			t.Errorf("error = %q, want substring %q", got, "HTTPS")
		}
	})

	t.Run("http_allowed_with_insecure_flag", func(t *testing.T) {
		oldArgs := os.Args
		defer func() { os.Args = oldArgs }()
		os.Args = []string{"code-reviewer", "--ci"}

		t.Setenv("GOOGLE_CLOUD_PROJECT", "p")
		t.Setenv("CI_PROJECT_ID", "1")
		t.Setenv("CI_MERGE_REQUEST_IID", "10")
		t.Setenv("GITLAB_TOKEN", "tok")
		t.Setenv("GITLAB_BASE_URL", "http://gitlab.internal")
		t.Setenv("CODE_REVIEWER_ALLOW_INSECURE", "true")

		cfg, err := Load()
		if err != nil {
			t.Fatalf("Load() unexpected error: %v", err)
		}
		if cfg.GitLabBaseURL != "http://gitlab.internal" {
			t.Errorf("GitLabBaseURL = %q, want %q", cfg.GitLabBaseURL, "http://gitlab.internal")
		}
	})
}

// TestLoad_YAMLConfig creates a temp .code-reviewer.yaml, changes into its
// directory, and verifies the YAML values are loaded.
func TestLoad_YAMLConfig(t *testing.T) {
	oldArgs := os.Args
	defer func() { os.Args = oldArgs }()
	os.Args = []string{"code-reviewer", "--diff"}

	t.Setenv("GOOGLE_CLOUD_PROJECT", "test-project")
	// Clear env vars that could override yaml values.
	t.Setenv("REVIEW_MODEL", "")
	t.Setenv("REVIEW_FOCUS", "")
	t.Setenv("REVIEW_MIN_SEVERITY", "")
	t.Setenv("REVIEW_EXTRA_RULES", "")
	t.Setenv("REVIEW_PROXY_URL", "")
	t.Setenv("REVIEW_TOKEN_LIMIT", "")
	t.Setenv("RE_REVIEW_TRIGGER", "")
	t.Setenv("REVIEW_RE_REVIEW_TRIGGER", "")

	tmpDir := t.TempDir()
	yamlContent := []byte(`model: yaml-model
token_limit: 450000
focus:
  - security
  - bugs
min_severity: medium
extra_rules: "always check for nil"
output_json: true
proxy_url: http://yaml-proxy:8181/proxy/google/
re_review_triggers:
  - "[custom-yaml-trigger]"
  - "[retest-all]"
`)
	if err := os.WriteFile(filepath.Join(tmpDir, ".code-reviewer.yaml"), yamlContent, 0o644); err != nil {
		t.Fatalf("writing yaml: %v", err)
	}

	oldDir, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd: %v", err)
	}
	defer os.Chdir(oldDir) //nolint:errcheck
	if err := os.Chdir(tmpDir); err != nil {
		t.Fatalf("Chdir: %v", err)
	}

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() unexpected error: %v", err)
	}

	if cfg.Model != "yaml-model" {
		t.Errorf("Model = %q, want %q", cfg.Model, "yaml-model")
	}
	if cfg.TokenLimit != 450000 {
		t.Errorf("TokenLimit = %d, want 450000", cfg.TokenLimit)
	}
	if len(cfg.Focus) != 2 || cfg.Focus[0] != "security" || cfg.Focus[1] != "bugs" {
		t.Errorf("Focus = %v, want [security bugs]", cfg.Focus)
	}
	if cfg.MinSeverity != SeverityMedium {
		t.Errorf("MinSeverity = %v, want SeverityMedium", cfg.MinSeverity)
	}
	if cfg.ExtraRules != "always check for nil" {
		t.Errorf("ExtraRules = %q, want %q", cfg.ExtraRules, "always check for nil")
	}
	if !cfg.OutputJSON {
		t.Error("OutputJSON = false, want true")
	}
	if cfg.ProxyURL != "http://yaml-proxy:8181/proxy/google/" {
		t.Errorf("ProxyURL = %q, want %q", cfg.ProxyURL, "http://yaml-proxy:8181/proxy/google/")
	}
	wantTriggers := []string{"[custom-yaml-trigger]", "[retest-all]"}
	if len(cfg.ReReviewTriggers) != len(wantTriggers) {
		t.Errorf("ReReviewTriggers = %v, want %v", cfg.ReReviewTriggers, wantTriggers)
	} else {
		for i := range wantTriggers {
			if cfg.ReReviewTriggers[i] != wantTriggers[i] {
				t.Errorf("ReReviewTriggers[%d] = %q, want %q", i, cfg.ReReviewTriggers[i], wantTriggers[i])
			}
		}
	}
}

// TestLoad_VersionFlag verifies that --version is accepted as a known flag and
// does not cause a parsing error (it's handled in main() before Load()).
func TestLoad_VersionFlag(t *testing.T) {
	oldArgs := os.Args
	defer func() { os.Args = oldArgs }()
	os.Args = []string{"code-reviewer", "--version", "--diff"}

	t.Setenv("GOOGLE_CLOUD_PROJECT", "test-project")

	_, err := Load()
	if err != nil {
		t.Fatalf("Load() unexpected error with --version: %v", err)
	}
}

// TestLoad_JSONFlag verifies that the --json flag sets OutputJSON.
func TestLoad_JSONFlag(t *testing.T) {
	oldArgs := os.Args
	defer func() { os.Args = oldArgs }()
	os.Args = []string{"code-reviewer", "--diff", "--json"}

	t.Setenv("GOOGLE_CLOUD_PROJECT", "test-project")
	t.Setenv("REVIEW_OUTPUT_JSON", "")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() unexpected error: %v", err)
	}

	if !cfg.OutputJSON {
		t.Error("OutputJSON = false, want true (--json flag should set it)")
	}
}

// TestLoad_ProxyURLFlag verifies that the --proxy-url flag sets ProxyURL.
func TestLoad_ProxyURLFlag(t *testing.T) {
	oldArgs := os.Args
	defer func() { os.Args = oldArgs }()
	os.Args = []string{"code-reviewer", "--diff", "--proxy-url", "http://localhost:8181/proxy/google/"}

	t.Setenv("GOOGLE_CLOUD_PROJECT", "test-project")
	t.Setenv("REVIEW_PROXY_URL", "")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() unexpected error: %v", err)
	}

	if cfg.ProxyURL != "http://localhost:8181/proxy/google/" {
		t.Errorf("ProxyURL = %q, want %q", cfg.ProxyURL, "http://localhost:8181/proxy/google/")
	}
}

// TestLoad_ProxyURLEnv verifies that REVIEW_PROXY_URL env var sets ProxyURL.
func TestLoad_ProxyURLEnv(t *testing.T) {
	oldArgs := os.Args
	defer func() { os.Args = oldArgs }()
	os.Args = []string{"code-reviewer", "--diff"}

	t.Setenv("GOOGLE_CLOUD_PROJECT", "test-project")
	t.Setenv("REVIEW_PROXY_URL", "https://candela.example.com/proxy/google/")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() unexpected error: %v", err)
	}

	if cfg.ProxyURL != "https://candela.example.com/proxy/google/" {
		t.Errorf("ProxyURL = %q, want %q", cfg.ProxyURL, "https://candela.example.com/proxy/google/")
	}
}

// TestLoad_ProxyURLFlagOverridesEnv verifies that --proxy-url flag overrides
// REVIEW_PROXY_URL env var.
func TestLoad_ProxyURLFlagOverridesEnv(t *testing.T) {
	oldArgs := os.Args
	defer func() { os.Args = oldArgs }()
	os.Args = []string{"code-reviewer", "--diff", "--proxy-url", "http://flag-proxy/"}

	t.Setenv("GOOGLE_CLOUD_PROJECT", "test-project")
	t.Setenv("REVIEW_PROXY_URL", "http://env-proxy/")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() unexpected error: %v", err)
	}

	if cfg.ProxyURL != "http://flag-proxy/" {
		t.Errorf("ProxyURL = %q, want %q (flag should override env)", cfg.ProxyURL, "http://flag-proxy/")
	}
}

// TestLoad_FullPrecedenceChain verifies that all three config layers are
// applied in the correct order: yaml < env < flag.
func TestLoad_FullPrecedenceChain(t *testing.T) {
	oldArgs := os.Args
	defer func() { os.Args = oldArgs }()
	os.Args = []string{
		"code-reviewer",
		"--diff",
		"--model", "flag-model",
		"--min-severity", "critical",
	}

	t.Setenv("GOOGLE_CLOUD_PROJECT", "test-project")
	t.Setenv("REVIEW_MODEL", "env-model-should-lose-to-flag")
	t.Setenv("REVIEW_MIN_SEVERITY", "medium")
	t.Setenv("REVIEW_FOCUS", "")
	t.Setenv("REVIEW_EXTRA_RULES", "")
	t.Setenv("REVIEW_PROXY_URL", "")

	// Write YAML with different values for everything.
	tmpDir := t.TempDir()
	yamlContent := []byte(`model: yaml-model-should-lose
focus:
  - docs
min_severity: low
extra_rules: "yaml-rule"
`)
	if err := os.WriteFile(filepath.Join(tmpDir, ".code-reviewer.yaml"), yamlContent, 0o644); err != nil {
		t.Fatalf("writing yaml: %v", err)
	}

	oldDir, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd: %v", err)
	}
	defer os.Chdir(oldDir) //nolint:errcheck
	if err := os.Chdir(tmpDir); err != nil {
		t.Fatalf("Chdir: %v", err)
	}

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() unexpected error: %v", err)
	}

	// Flag wins over env and yaml.
	if cfg.Model != "flag-model" {
		t.Errorf("Model = %q, want %q (flag should win)", cfg.Model, "flag-model")
	}
	// Flag wins over env.
	if cfg.MinSeverity != SeverityCritical {
		t.Errorf("MinSeverity = %v, want SeverityCritical (flag should win over env)", cfg.MinSeverity)
	}
	// YAML wins when no env or flag set.
	if len(cfg.Focus) != 1 || cfg.Focus[0] != "docs" {
		t.Errorf("Focus = %v, want [docs] (yaml should apply when no env/flag)", cfg.Focus)
	}
	if cfg.ExtraRules != "yaml-rule" {
		t.Errorf("ExtraRules = %q, want %q (yaml should apply when no env/flag)", cfg.ExtraRules, "yaml-rule")
	}
}

// TestLoad_EnvOverridesYAML verifies that env vars override YAML config when
// no flags are set.
func TestLoad_EnvOverridesYAML(t *testing.T) {
	oldArgs := os.Args
	defer func() { os.Args = oldArgs }()
	os.Args = []string{"code-reviewer", "--diff"}

	t.Setenv("GOOGLE_CLOUD_PROJECT", "test-project")
	t.Setenv("REVIEW_MODEL", "env-model")
	t.Setenv("REVIEW_FOCUS", "security,bugs")
	t.Setenv("REVIEW_EXTRA_RULES", "env-rule")
	t.Setenv("REVIEW_PROXY_URL", "")

	tmpDir := t.TempDir()
	yamlContent := []byte(`model: yaml-model-should-lose
focus:
  - docs
extra_rules: "yaml-rule-should-lose"
`)
	if err := os.WriteFile(filepath.Join(tmpDir, ".code-reviewer.yaml"), yamlContent, 0o644); err != nil {
		t.Fatalf("writing yaml: %v", err)
	}

	oldDir, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd: %v", err)
	}
	defer os.Chdir(oldDir) //nolint:errcheck
	if err := os.Chdir(tmpDir); err != nil {
		t.Fatalf("Chdir: %v", err)
	}

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() unexpected error: %v", err)
	}

	if cfg.Model != "env-model" {
		t.Errorf("Model = %q, want %q (env should override yaml)", cfg.Model, "env-model")
	}
	if len(cfg.Focus) != 2 || cfg.Focus[0] != "security" || cfg.Focus[1] != "bugs" {
		t.Errorf("Focus = %v, want [security bugs] (env should override yaml)", cfg.Focus)
	}
	if cfg.ExtraRules != "env-rule" {
		t.Errorf("ExtraRules = %q, want %q (env should override yaml)", cfg.ExtraRules, "env-rule")
	}
}

// TestLoad_FlagAndEnvOptions is a table-driven test consolidating all
// individual flag and env-var option tests.
func TestLoad_FlagAndEnvOptions(t *testing.T) {
	tests := []struct {
		name   string
		args   []string
		env    map[string]string
		assert func(t *testing.T, cfg *Config)
	}{
		{
			name: "incremental_flag",
			args: []string{"code-reviewer", "--diff", "--incremental"},
			env:  map[string]string{"GOOGLE_CLOUD_PROJECT": "test-project", "INCREMENTAL": ""},
			assert: func(t *testing.T, cfg *Config) {
				if !cfg.Incremental {
					t.Error("Incremental = false, want true")
				}
			},
		},
		{
			name: "incremental_env",
			args: []string{"code-reviewer", "--diff"},
			env:  map[string]string{"GOOGLE_CLOUD_PROJECT": "test-project", "INCREMENTAL": "true"},
			assert: func(t *testing.T, cfg *Config) {
				if !cfg.Incremental {
					t.Error("Incremental = false, want true")
				}
			},
		},
		{
			name: "sarif_flag",
			args: []string{"code-reviewer", "--diff", "--sarif", "results.sarif"},
			env:  map[string]string{"GOOGLE_CLOUD_PROJECT": "test-project", "SARIF_OUTPUT": ""},
			assert: func(t *testing.T, cfg *Config) {
				if cfg.SARIFOutput != "results.sarif" {
					t.Errorf("SARIFOutput = %q, want %q", cfg.SARIFOutput, "results.sarif")
				}
			},
		},
		{
			name: "sarif_env",
			args: []string{"code-reviewer", "--diff"},
			env:  map[string]string{"GOOGLE_CLOUD_PROJECT": "test-project", "SARIF_OUTPUT": "env.sarif"},
			assert: func(t *testing.T, cfg *Config) {
				if cfg.SARIFOutput != "env.sarif" {
					t.Errorf("SARIFOutput = %q, want %q", cfg.SARIFOutput, "env.sarif")
				}
			},
		},
		{
			name: "models_consensus",
			args: []string{
				"code-reviewer", "--diff",
				"--models", "gemini-2.5-flash,claude-sonnet-4",
				"--consensus-threshold", "2",
			},
			env: map[string]string{"GOOGLE_CLOUD_PROJECT": "test-project", "REVIEW_MODELS": ""},
			assert: func(t *testing.T, cfg *Config) {
				if len(cfg.Models) != 2 || cfg.Models[0] != "gemini-2.5-flash" || cfg.Models[1] != "claude-sonnet-4" {
					t.Errorf("Models = %v, want [gemini-2.5-flash claude-sonnet-4]", cfg.Models)
				}
				if cfg.ConsensusThreshold != 2 {
					t.Errorf("ConsensusThreshold = %d, want 2", cfg.ConsensusThreshold)
				}
			},
		},
		{
			name: "no_color_flag",
			args: []string{"code-reviewer", "--diff", "--no-color"},
			env:  map[string]string{"GOOGLE_CLOUD_PROJECT": "test-project"},
			assert: func(t *testing.T, cfg *Config) {
				if !cfg.NoColor {
					t.Error("NoColor = false, want true")
				}
			},
		},
		{
			name: "no_color_env",
			args: []string{"code-reviewer", "--diff"},
			env:  map[string]string{"GOOGLE_CLOUD_PROJECT": "test-project", "NO_COLOR": "1"},
			assert: func(t *testing.T, cfg *Config) {
				if !cfg.NoColor {
					t.Error("NoColor = false, want true (NO_COLOR env should set it)")
				}
			},
		},
		{
			name: "custom_prompt_flag",
			args: []string{"code-reviewer", "--diff", "--custom-prompt", "my-prompt.md"},
			env:  map[string]string{"GOOGLE_CLOUD_PROJECT": "test-project", "REVIEW_CUSTOM_PROMPT": ""},
			assert: func(t *testing.T, cfg *Config) {
				if cfg.CustomPrompt != "my-prompt.md" {
					t.Errorf("CustomPrompt = %q, want %q", cfg.CustomPrompt, "my-prompt.md")
				}
			},
		},
		{
			name: "diff_ref",
			args: []string{"code-reviewer", "--diff", "origin/develop"},
			env:  map[string]string{"GOOGLE_CLOUD_PROJECT": "test-project"},
			assert: func(t *testing.T, cfg *Config) {
				if cfg.DiffRef != "origin/develop" {
					t.Errorf("DiffRef = %q, want %q", cfg.DiffRef, "origin/develop")
				}
			},
		},
		{
			name: "files_mode",
			args: []string{"code-reviewer", "--files", "main.go,utils.go"},
			env:  map[string]string{"GOOGLE_CLOUD_PROJECT": "test-project"},
			assert: func(t *testing.T, cfg *Config) {
				if cfg.Mode() != "files" {
					t.Errorf("Mode() = %q, want %q", cfg.Mode(), "files")
				}
				if len(cfg.Files) != 2 || cfg.Files[0] != "main.go" || cfg.Files[1] != "utils.go" {
					t.Errorf("Files = %v, want [main.go utils.go]", cfg.Files)
				}
			},
		},
		{
			name: "cleanup_mode_flag",
			args: []string{"code-reviewer", "--diff", "--cleanup-mode", "resolve"},
			env:  map[string]string{"GOOGLE_CLOUD_PROJECT": "test-project"},
			assert: func(t *testing.T, cfg *Config) {
				if cfg.CleanupMode != CleanupModeResolve {
					t.Errorf("CleanupMode = %q, want %q", cfg.CleanupMode, CleanupModeResolve)
				}
			},
		},
		{
			name: "cleanup_mode_env",
			args: []string{"code-reviewer", "--diff"},
			env:  map[string]string{"GOOGLE_CLOUD_PROJECT": "test-project", "CODE_REVIEWER_CLEANUP_MODE": "resolve"},
			assert: func(t *testing.T, cfg *Config) {
				if cfg.CleanupMode != CleanupModeResolve {
					t.Errorf("CleanupMode = %q, want %q", cfg.CleanupMode, CleanupModeResolve)
				}
			},
		},
		{
			name: "cleanup_mode_flag_over_env",
			args: []string{"code-reviewer", "--diff", "--cleanup-mode", "delete"},
			env:  map[string]string{"GOOGLE_CLOUD_PROJECT": "test-project", "CODE_REVIEWER_CLEANUP_MODE": "resolve"},
			assert: func(t *testing.T, cfg *Config) {
				if cfg.CleanupMode != CleanupModeDelete {
					t.Errorf("CleanupMode = %q, want %q (flag should override env)", cfg.CleanupMode, CleanupModeDelete)
				}
			},
		},
		{
			name: "update_description_flag",
			args: []string{"code-reviewer", "--diff", "--update-description"},
			env:  map[string]string{"GOOGLE_CLOUD_PROJECT": "test-project"},
			assert: func(t *testing.T, cfg *Config) {
				if !cfg.UpdateDescription {
					t.Errorf("UpdateDescription = false, want true")
				}
			},
		},
		{
			name: "update_description_env",
			args: []string{"code-reviewer", "--diff"},
			env:  map[string]string{"GOOGLE_CLOUD_PROJECT": "test-project", "CODE_REVIEWER_UPDATE_DESCRIPTION": "true"},
			assert: func(t *testing.T, cfg *Config) {
				if !cfg.UpdateDescription {
					t.Errorf("UpdateDescription = false, want true")
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			oldArgs := os.Args
			defer func() { os.Args = oldArgs }()
			os.Args = tt.args

			for k, v := range tt.env {
				t.Setenv(k, v)
			}

			cfg, err := Load()
			if err != nil {
				t.Fatalf("Load() unexpected error: %v", err)
			}
			tt.assert(t, cfg)
		})
	}
}

// contains is a helper to check if s contains substr.
func contains(s, substr string) bool {
	return len(substr) > 0 && len(s) >= len(substr) && containsStr(s, substr)
}

func containsStr(s, substr string) bool {
	for i := 0; i <= len(s)-len(substr); i++ {
		if s[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}

func TestLoad_APIURLBypassesGCPProject(t *testing.T) {
	// When api_url is set, GOOGLE_CLOUD_PROJECT should NOT be required.
	oldArgs := os.Args
	defer func() { os.Args = oldArgs }()
	os.Args = []string{"code-reviewer", "--diff", "--api-url", "https://candela.example.com/v1"}

	// Clear GOOGLE_CLOUD_PROJECT to prove it's not needed.
	t.Setenv("GOOGLE_CLOUD_PROJECT", "")
	t.Setenv("REVIEW_API_URL", "")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error: %v — expected no error when api_url bypasses GCP project", err)
	}
	if cfg.APIURL != "https://candela.example.com/v1" {
		t.Errorf("APIURL = %q, want https://candela.example.com/v1", cfg.APIURL)
	}
	if cfg.GCPProject != "" {
		t.Errorf("GCPProject = %q, want empty", cfg.GCPProject)
	}
}

func TestLoad_NoAPIURLRequiresGCPProject(t *testing.T) {
	// Without api_url, GOOGLE_CLOUD_PROJECT should still be required.
	oldArgs := os.Args
	defer func() { os.Args = oldArgs }()
	os.Args = []string{"code-reviewer", "--diff"}

	t.Setenv("GOOGLE_CLOUD_PROJECT", "")
	t.Setenv("REVIEW_API_URL", "")

	_, err := Load()
	if err == nil {
		t.Fatal("expected error when no GCP project and no api_url")
	}
	errStr := err.Error()
	if !containsStr(errStr, "GOOGLE_CLOUD_PROJECT") {
		t.Errorf("error = %q, want mention of GOOGLE_CLOUD_PROJECT", errStr)
	}
	if !containsStr(errStr, "api-url") {
		t.Errorf("error = %q, want mention of api-url alternative", errStr)
	}
}

// TestIntentReview_DefaultOnInCI verifies intent is auto-enabled in CI mode.
func TestIntentReview_DefaultOnInCI(t *testing.T) {
	oldArgs := os.Args
	defer func() { os.Args = oldArgs }()
	os.Args = []string{"code-reviewer", "--ci"}

	t.Setenv("GOOGLE_CLOUD_PROJECT", "test-project")
	t.Setenv("CI_PROJECT_ID", "123")
	t.Setenv("CI_MERGE_REQUEST_IID", "456")
	t.Setenv("GITLAB_TOKEN", "test-token")
	t.Setenv("REVIEW_INTENT", "")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() unexpected error: %v", err)
	}
	if !cfg.IntentReview {
		t.Error("IntentReview should be true in CI mode by default")
	}
}

// TestIntentReview_YAMLFalseOverridesCIDefault verifies YAML intent_review: false
// prevents CI auto-enable.
func TestIntentReview_YAMLFalseOverridesCIDefault(t *testing.T) {
	oldArgs := os.Args
	defer func() { os.Args = oldArgs }()
	os.Args = []string{"code-reviewer", "--ci"}

	t.Setenv("GOOGLE_CLOUD_PROJECT", "test-project")
	t.Setenv("CI_PROJECT_ID", "123")
	t.Setenv("CI_MERGE_REQUEST_IID", "456")
	t.Setenv("GITLAB_TOKEN", "test-token")
	t.Setenv("REVIEW_INTENT", "")

	tmpDir := t.TempDir()
	yamlContent := []byte("intent_review: false\n")
	if err := os.WriteFile(filepath.Join(tmpDir, ".code-reviewer.yaml"), yamlContent, 0o644); err != nil {
		t.Fatalf("writing yaml: %v", err)
	}

	oldDir, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd: %v", err)
	}
	defer os.Chdir(oldDir) //nolint:errcheck
	if err := os.Chdir(tmpDir); err != nil {
		t.Fatalf("Chdir: %v", err)
	}

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() unexpected error: %v", err)
	}
	if cfg.IntentReview {
		t.Error("IntentReview should be false when YAML sets intent_review: false, even in CI")
	}
}

// TestIntentReview_EnvFalseOverridesCIDefault verifies REVIEW_INTENT=false
// prevents CI auto-enable.
func TestIntentReview_EnvFalseOverridesCIDefault(t *testing.T) {
	oldArgs := os.Args
	defer func() { os.Args = oldArgs }()
	os.Args = []string{"code-reviewer", "--ci"}

	t.Setenv("GOOGLE_CLOUD_PROJECT", "test-project")
	t.Setenv("CI_PROJECT_ID", "123")
	t.Setenv("CI_MERGE_REQUEST_IID", "456")
	t.Setenv("GITLAB_TOKEN", "test-token")
	t.Setenv("REVIEW_INTENT", "false")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() unexpected error: %v", err)
	}
	if cfg.IntentReview {
		t.Error("IntentReview should be false when REVIEW_INTENT=false, even in CI")
	}
}

// TestIntentReview_DefaultOffLocal verifies intent is off in local/diff mode.
func TestIntentReview_DefaultOffLocal(t *testing.T) {
	oldArgs := os.Args
	defer func() { os.Args = oldArgs }()
	os.Args = []string{"code-reviewer", "--diff"}

	t.Setenv("GOOGLE_CLOUD_PROJECT", "test-project")
	t.Setenv("REVIEW_INTENT", "")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() unexpected error: %v", err)
	}
	if cfg.IntentReview {
		t.Error("IntentReview should be false in diff mode by default")
	}
}

// TestIntentReview_MutuallyExclusiveWithSummarize verifies that --intent and
// --summarize cannot be used together.
func TestIntentReview_MutuallyExclusiveWithSummarize(t *testing.T) {
	oldArgs := os.Args
	defer func() { os.Args = oldArgs }()
	os.Args = []string{"code-reviewer", "--diff", "--intent", "--summarize"}

	t.Setenv("GOOGLE_CLOUD_PROJECT", "test-project")
	t.Setenv("REVIEW_INTENT", "")

	_, err := Load()
	if err == nil {
		t.Fatal("expected error for --intent + --summarize")
	}
	if !containsStr(err.Error(), "mutually exclusive") {
		t.Errorf("error = %q, want mention of 'mutually exclusive'", err.Error())
	}
}

func TestLoad_InvalidCleanupMode(t *testing.T) {
	oldArgs := os.Args
	defer func() { os.Args = oldArgs }()
	os.Args = []string{"code-reviewer", "--diff", "--cleanup-mode", "archive"}

	t.Setenv("GOOGLE_CLOUD_PROJECT", "test-project")

	_, err := Load()
	if err == nil {
		t.Fatal("expected error for invalid cleanup-mode")
	}
	if !containsStr(err.Error(), "invalid cleanup-mode") {
		t.Errorf("error = %q, want mention of 'invalid cleanup-mode'", err.Error())
	}
}

func TestLoadGitHubCIEnv(t *testing.T) {
	oldArgs := os.Args
	defer func() { os.Args = oldArgs }()
	os.Args = []string{"code-reviewer", "--ci"}

	t.Setenv("GOOGLE_CLOUD_PROJECT", "test-project")
	t.Setenv("CI_PROJECT_ID", "") // Clear competing GitLab CI variable.
	t.Setenv("GITHUB_ACTIONS", "true")
	t.Setenv("GITHUB_REPOSITORY", "owner/repo")
	t.Setenv("GITHUB_EVENT_NAME", "pull_request")
	t.Setenv("GITHUB_TOKEN", "ghp_test")
	// Also need GITHUB_REF so it parses MR IID
	t.Setenv("GITHUB_REF", "refs/pull/42/merge")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() unexpected error: %v", err)
	}

	if cfg.Platform != "github" {
		t.Errorf("Platform = %q, want 'github'", cfg.Platform)
	}
	if cfg.CIProjectID != "owner/repo" {
		t.Errorf("CIProjectID = %q, want 'owner/repo'", cfg.CIProjectID)
	}
	if cfg.CIMergeRequestID != "42" {
		t.Errorf("CIMergeRequestID = %q, want '42'", cfg.CIMergeRequestID)
	}
}

func TestLoad_CICommitMessage_GitLab(t *testing.T) {
	oldArgs := os.Args
	defer func() { os.Args = oldArgs }()
	os.Args = []string{"code-reviewer", "--ci"}

	t.Setenv("GOOGLE_CLOUD_PROJECT", "test-project")
	t.Setenv("CI_PROJECT_ID", "123")
	t.Setenv("CI_MERGE_REQUEST_IID", "456")
	t.Setenv("GITLAB_TOKEN", "glpat-test")
	t.Setenv("CI_COMMIT_MESSAGE", "feat: exciting feature [re-review]")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() unexpected error: %v", err)
	}

	if cfg.Platform != "gitlab" {
		t.Errorf("Platform = %q, want 'gitlab'", cfg.Platform)
	}
	if cfg.CICommitMessage != "feat: exciting feature [re-review]" {
		t.Errorf("CICommitMessage = %q, want %q", cfg.CICommitMessage, "feat: exciting feature [re-review]")
	}
}

func TestLoad_CICommitMessage_GitHub(t *testing.T) {
	oldArgs := os.Args
	defer func() { os.Args = oldArgs }()
	os.Args = []string{"code-reviewer", "--ci"}

	t.Setenv("GOOGLE_CLOUD_PROJECT", "test-project")
	t.Setenv("CI_PROJECT_ID", "")
	t.Setenv("GITHUB_ACTIONS", "true")
	t.Setenv("GITHUB_REPOSITORY", "owner/repo")
	t.Setenv("GITHUB_TOKEN", "ghp_test")
	t.Setenv("GITHUB_REF", "refs/pull/42/merge")
	t.Setenv("CI_COMMIT_MESSAGE", "fix: bug fix [full-review]")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() unexpected error: %v", err)
	}

	if cfg.Platform != "github" {
		t.Errorf("Platform = %q, want 'github'", cfg.Platform)
	}
	if cfg.CICommitMessage != "fix: bug fix [full-review]" {
		t.Errorf("CICommitMessage = %q, want %q", cfg.CICommitMessage, "fix: bug fix [full-review]")
	}
}

func TestLoad_CICommitMessage_GitHub_EventPath(t *testing.T) {
	oldArgs := os.Args
	defer func() { os.Args = oldArgs }()
	os.Args = []string{"code-reviewer", "--ci"}

	tmpDir := t.TempDir()
	eventFile := filepath.Join(tmpDir, "event.json")
	eventPayload := []byte(`{"head_commit":{"message":"chore: push commit [re-review]\n\nDetailed message"}}`)
	if err := os.WriteFile(eventFile, eventPayload, 0o644); err != nil {
		t.Fatalf("writing event file: %v", err)
	}

	t.Setenv("GOOGLE_CLOUD_PROJECT", "test-project")
	t.Setenv("CI_PROJECT_ID", "")
	t.Setenv("GITHUB_ACTIONS", "true")
	t.Setenv("GITHUB_REPOSITORY", "owner/repo")
	t.Setenv("GITHUB_TOKEN", "ghp_test")
	t.Setenv("GITHUB_REF", "refs/pull/42/merge")
	t.Setenv("CI_COMMIT_MESSAGE", "") // Unset CI_COMMIT_MESSAGE so it falls back to GITHUB_EVENT_PATH.
	t.Setenv("GITHUB_EVENT_PATH", eventFile)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() unexpected error: %v", err)
	}

	if cfg.CICommitMessage != "chore: push commit [re-review]\n\nDetailed message" {
		t.Errorf("CICommitMessage = %q, want %q", cfg.CICommitMessage, "chore: push commit [re-review]\n\nDetailed message")
	}
}

func TestLoad_ReviewReReviewTrigger_FallbackEnv(t *testing.T) {
	oldArgs := os.Args
	defer func() { os.Args = oldArgs }()
	os.Args = []string{"code-reviewer", "--diff"}

	t.Setenv("GOOGLE_CLOUD_PROJECT", "test-project")
	t.Setenv("RE_REVIEW_TRIGGER", "")
	t.Setenv("REVIEW_RE_REVIEW_TRIGGER", "[fallback-trigger]")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() unexpected error: %v", err)
	}

	if len(cfg.ReReviewTriggers) != 1 || cfg.ReReviewTriggers[0] != "[fallback-trigger]" {
		t.Errorf("ReReviewTriggers = %v, want [[fallback-trigger]]", cfg.ReReviewTriggers)
	}
}

func TestProperty_SplitAndTrim(t *testing.T) {
	// Property-Based Test:
	// For any string:
	// 1. No item in splitAndTrim(s) is empty.
	// 2. No item in splitAndTrim(s) has leading or trailing whitespace.
	// 3. Idempotency: re-splitting the comma-joined result produces the exact same slice.
	property := func(s string) bool {
		parts := splitAndTrim(s)
		for _, part := range parts {
			if part == "" {
				return false
			}
			if strings.TrimSpace(part) != part {
				return false
			}
		}

		// Idempotency check:
		joined := strings.Join(parts, ",")
		reparts := splitAndTrim(joined)
		if len(parts) == 0 && len(reparts) == 0 {
			return true
		}
		return reflect.DeepEqual(parts, reparts)
	}

	if err := quick.Check(property, &quick.Config{MaxCount: 500}); err != nil {
		t.Fatalf("Property TestProperty_SplitAndTrim failed: %v", err)
	}
}

func TestLoad_TokenLimitPrecedence(t *testing.T) {
	oldArgs := os.Args
	defer func() { os.Args = oldArgs }()

	tmpDir := t.TempDir()
	yamlContent := []byte("token_limit: 100000\n")
	if err := os.WriteFile(filepath.Join(tmpDir, ".code-reviewer.yaml"), yamlContent, 0o644); err != nil {
		t.Fatalf("writing yaml: %v", err)
	}
	oldDir, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd: %v", err)
	}
	defer os.Chdir(oldDir) //nolint:errcheck
	if err := os.Chdir(tmpDir); err != nil {
		t.Fatalf("Chdir: %v", err)
	}

	t.Setenv("GOOGLE_CLOUD_PROJECT", "test-project")

	// 1. YAML value applies when no env or flag set.
	os.Args = []string{"code-reviewer", "--diff"}
	t.Setenv("REVIEW_TOKEN_LIMIT", "")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() err: %v", err)
	}
	if cfg.TokenLimit != 100000 {
		t.Errorf("TokenLimit = %d, want 100000 (from YAML)", cfg.TokenLimit)
	}

	// 2. Env overrides YAML.
	t.Setenv("REVIEW_TOKEN_LIMIT", "200000")
	cfg, err = Load()
	if err != nil {
		t.Fatalf("Load() err: %v", err)
	}
	if cfg.TokenLimit != 200000 {
		t.Errorf("TokenLimit = %d, want 200000 (from Env)", cfg.TokenLimit)
	}

	// 3. Flag overrides Env and YAML.
	os.Args = []string{"code-reviewer", "--diff", "--token-limit", "300000"}
	cfg, err = Load()
	if err != nil {
		t.Fatalf("Load() err: %v", err)
	}
	if cfg.TokenLimit != 300000 {
		t.Errorf("TokenLimit = %d, want 300000 (from Flag)", cfg.TokenLimit)
	}

	// 3b. Explicit flag --token-limit 0 resets to 0 (model defaults), overriding Env and YAML.
	os.Args = []string{"code-reviewer", "--diff", "--token-limit", "0"}
	cfg, err = Load()
	if err != nil {
		t.Fatalf("Load() err: %v", err)
	}
	if cfg.TokenLimit != 0 {
		t.Errorf("TokenLimit = %d, want 0 (explicit --token-limit 0 resets to model defaults)", cfg.TokenLimit)
	}

	// 4. Invalid env values are ignored and fall back to YAML.
	os.Args = []string{"code-reviewer", "--diff"}
	t.Setenv("REVIEW_TOKEN_LIMIT", "not-a-number")
	cfg, err = Load()
	if err != nil {
		t.Fatalf("Load() err: %v", err)
	}
	if cfg.TokenLimit != 100000 {
		t.Errorf("TokenLimit = %d, want 100000 (invalid env ignored)", cfg.TokenLimit)
	}

	t.Setenv("REVIEW_TOKEN_LIMIT", "-50")
	cfg, err = Load()
	if err != nil {
		t.Fatalf("Load() err: %v", err)
	}
	if cfg.TokenLimit != 100000 {
		t.Errorf("TokenLimit = %d, want 100000 (negative env ignored)", cfg.TokenLimit)
	}

	// 5. Negative flag value is ignored, keeping Env/YAML.
	t.Setenv("REVIEW_TOKEN_LIMIT", "200000")
	os.Args = []string{"code-reviewer", "--diff", "--token-limit", "-100"}
	cfg, err = Load()
	if err != nil {
		t.Fatalf("Load() err: %v", err)
	}
	if cfg.TokenLimit != 200000 {
		t.Errorf("TokenLimit = %d, want 200000 (negative flag ignored, retaining Env)", cfg.TokenLimit)
	}
}

func TestLoad_ContextFilesPrecedenceAndValidation(t *testing.T) {
	oldArgs := os.Args
	defer func() { os.Args = oldArgs }()

	tmpDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmpDir, ".code-reviewer.yaml"), []byte("context_files: [AGENTS.md]\n"), 0o644); err != nil {
		t.Fatalf("writing yaml: %v", err)
	}
	t.Chdir(tmpDir)
	t.Setenv("GOOGLE_CLOUD_PROJECT", "test-project")
	t.Setenv("REVIEW_CONTEXT_FILES", "")

	os.Args = []string{"code-reviewer", "--diff"}
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() err: %v", err)
	}
	if got := strings.Join(cfg.ContextFiles, ","); got != "AGENTS.md" {
		t.Errorf("ContextFiles = %q, want AGENTS.md (from YAML)", got)
	}

	t.Setenv("REVIEW_CONTEXT_FILES", "CLAUDE.md, NOTES.md")
	cfg, err = Load()
	if err != nil {
		t.Fatalf("Load() err: %v", err)
	}
	if got := strings.Join(cfg.ContextFiles, ","); got != "CLAUDE.md,NOTES.md" {
		t.Errorf("ContextFiles = %q, want CLAUDE.md,NOTES.md (from env)", got)
	}

	os.Args = []string{"code-reviewer", "--diff", "--context-files", "GUIDE.md"}
	cfg, err = Load()
	if err != nil {
		t.Fatalf("Load() err: %v", err)
	}
	if got := strings.Join(cfg.ContextFiles, ","); got != "GUIDE.md" {
		t.Errorf("ContextFiles = %q, want GUIDE.md (from flag)", got)
	}

	os.Args = []string{"code-reviewer", "--diff", "--context-files", "../secrets.md"}
	if _, err := Load(); err == nil {
		t.Error("expected validation error for context file name containing a path separator")
	}
}

func TestLoad_ConfidenceFloorPrecedence(t *testing.T) {
	oldArgs := os.Args
	defer func() { os.Args = oldArgs }()

	tmpDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmpDir, ".code-reviewer.yaml"), []byte("confidence_floor: 60\n"), 0o644); err != nil {
		t.Fatalf("writing yaml: %v", err)
	}
	oldDir, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd: %v", err)
	}
	defer os.Chdir(oldDir) //nolint:errcheck
	if err := os.Chdir(tmpDir); err != nil {
		t.Fatalf("Chdir: %v", err)
	}
	t.Setenv("GOOGLE_CLOUD_PROJECT", "test-project")

	os.Args = []string{"code-reviewer", "--diff"}
	t.Setenv("REVIEW_CONFIDENCE_FLOOR", "")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() err: %v", err)
	}
	if cfg.ConfidenceFloor != 60 {
		t.Errorf("ConfidenceFloor = %d, want 60 (from YAML)", cfg.ConfidenceFloor)
	}

	t.Setenv("REVIEW_CONFIDENCE_FLOOR", "70")
	if cfg, err = Load(); err != nil {
		t.Fatalf("Load() err: %v", err)
	}
	if cfg.ConfidenceFloor != 70 {
		t.Errorf("ConfidenceFloor = %d, want 70 (from env)", cfg.ConfidenceFloor)
	}

	os.Args = []string{"code-reviewer", "--diff", "--confidence-floor", "90"}
	if cfg, err = Load(); err != nil {
		t.Fatalf("Load() err: %v", err)
	}
	if cfg.ConfidenceFloor != 90 {
		t.Errorf("ConfidenceFloor = %d, want 90 (from flag)", cfg.ConfidenceFloor)
	}
}

func TestLoad_ConfidenceFloorDefaultAndValidation(t *testing.T) {
	oldArgs := os.Args
	defer func() { os.Args = oldArgs }()
	t.Setenv("GOOGLE_CLOUD_PROJECT", "test-project")
	t.Setenv("REVIEW_CONFIDENCE_FLOOR", "")
	oldDir, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd: %v", err)
	}
	defer os.Chdir(oldDir) //nolint:errcheck
	if err := os.Chdir(t.TempDir()); err != nil {
		t.Fatalf("Chdir: %v", err)
	}

	os.Args = []string{"code-reviewer", "--diff"}
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() err: %v", err)
	}
	if cfg.ConfidenceFloor != 0 {
		t.Errorf("ConfidenceFloor = %d, want 0 (unset means the built-in 80)", cfg.ConfidenceFloor)
	}

	for _, bad := range []string{"101", "-5"} {
		os.Args = []string{"code-reviewer", "--diff", "--confidence-floor=" + bad}
		if _, err := Load(); err == nil {
			t.Errorf("--confidence-floor=%s: want validation error, got nil", bad)
		}
	}
}

// loadWithAgentScope runs Load() with the given YAML body and CLI args.
func loadWithAgentScope(t *testing.T, yamlBody string, args ...string) (*Config, error) {
	t.Helper()
	oldArgs := os.Args
	t.Cleanup(func() { os.Args = oldArgs })
	os.Args = append([]string{"code-reviewer", "--diff"}, args...)
	t.Setenv("GOOGLE_CLOUD_PROJECT", "test-project")

	tmpDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmpDir, ".code-reviewer.yaml"), []byte(yamlBody), 0o644); err != nil {
		t.Fatalf("writing yaml: %v", err)
	}
	oldDir, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd: %v", err)
	}
	t.Cleanup(func() { os.Chdir(oldDir) }) //nolint:errcheck
	if err := os.Chdir(tmpDir); err != nil {
		t.Fatalf("Chdir: %v", err)
	}
	return Load()
}

func TestLoad_AgentScope(t *testing.T) {
	tests := []struct {
		name    string
		yaml    string
		args    []string
		want    string
		wantErr bool
	}{
		{name: "default is all", want: "all"},
		{name: "yaml", yaml: "agent_scope: high_severity_only\n", want: "high_severity_only"},
		{name: "flag overrides yaml", yaml: "agent_scope: all\n", args: []string{"--agent-scope", "high_severity_only"}, want: "high_severity_only"},
		{name: "composes with --agent", args: []string{"--agent", "--agent-scope=high_severity_only"}, want: "high_severity_only"},
		{name: "invalid", yaml: "agent_scope: some\n", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := loadWithAgentScope(t, tt.yaml, tt.args...)
			if tt.wantErr {
				if err == nil {
					t.Fatal("Load() succeeded, want error")
				}
				return
			}
			if err != nil {
				t.Fatalf("Load() unexpected error: %v", err)
			}
			if cfg.AgentScope != tt.want {
				t.Errorf("AgentScope = %q, want %q", cfg.AgentScope, tt.want)
			}
		})
	}
}


// TestLoad_Temperature verifies the optional sampling temperature is unset by
// default and can be set from env, with the flag taking precedence.
func TestLoad_Temperature(t *testing.T) {
	oldArgs := os.Args
	defer func() { os.Args = oldArgs }()
	t.Setenv("GOOGLE_CLOUD_PROJECT", "test-project")

	t.Run("unset by default", func(t *testing.T) {
		os.Args = []string{"code-reviewer", "--diff"}
		t.Setenv("REVIEW_TEMPERATURE", "")
		cfg, err := Load()
		if err != nil {
			t.Fatalf("Load() unexpected error: %v", err)
		}
		if cfg.Temperature != nil {
			t.Errorf("Temperature = %v, want nil", *cfg.Temperature)
		}
	})

	t.Run("env zero is honoured", func(t *testing.T) {
		os.Args = []string{"code-reviewer", "--diff"}
		t.Setenv("REVIEW_TEMPERATURE", "0")
		cfg, err := Load()
		if err != nil {
			t.Fatalf("Load() unexpected error: %v", err)
		}
		if cfg.Temperature == nil || *cfg.Temperature != 0 {
			t.Errorf("Temperature = %v, want 0", cfg.Temperature)
		}
	})

	t.Run("flag overrides env", func(t *testing.T) {
		os.Args = []string{"code-reviewer", "--diff", "--temperature", "0.5"}
		t.Setenv("REVIEW_TEMPERATURE", "0")
		cfg, err := Load()
		if err != nil {
			t.Fatalf("Load() unexpected error: %v", err)
		}
		if cfg.Temperature == nil || *cfg.Temperature != 0.5 {
			t.Errorf("Temperature = %v, want 0.5", cfg.Temperature)
		}
	})

	t.Run("out of range flag is rejected", func(t *testing.T) {
		os.Args = []string{"code-reviewer", "--diff", "--temperature", "3"}
		t.Setenv("REVIEW_TEMPERATURE", "")
		if _, err := Load(); err == nil {
			t.Error("Load() error = nil, want out-of-range error")
		}
	})
}

func TestLoad_DiffRefAndStrayArguments(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		wantRef string
		wantErr string // substring; empty = no error.
	}{
		{"flags before the ref", []string{"--diff", "--dry-run", "--json", "origin/main"}, "origin/main", ""},
		{"no ref", []string{"--diff", "--json"}, "", ""},
		{"flag after the ref", []string{"--diff", "origin/main", "--dry-run"}, "", `unexpected argument "--dry-run"`},
		{"two refs", []string{"--diff", "origin/main", "HEAD~1"}, "", `unexpected argument "HEAD~1"`},
		{"positional without --diff", []string{"--files", "a.go", "b.go"}, "", `unexpected argument "b.go"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			oldArgs := os.Args
			defer func() { os.Args = oldArgs }()
			os.Args = append([]string{"code-reviewer"}, tt.args...)
			t.Setenv("GOOGLE_CLOUD_PROJECT", "test-project")

			cfg, err := Load()
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("Load() error = %v, want it to contain %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("Load() unexpected error: %v", err)
			}
			if cfg.DiffRef != tt.wantRef {
				t.Errorf("DiffRef = %q, want %q", cfg.DiffRef, tt.wantRef)
			}
		})
	}
}

// TestLoad_UseTemperature verifies use_temperature is on by default, can be
// turned off from YAML, env and flag with the usual precedence, and cannot be
// combined with an explicit temperature.
func TestLoad_UseTemperature(t *testing.T) {
	oldArgs := os.Args
	t.Cleanup(func() { os.Args = oldArgs })
	t.Setenv("GOOGLE_CLOUD_PROJECT", "test-project")

	inRepo := func(t *testing.T, yaml string) {
		t.Helper()
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, ".code-reviewer.yaml"), []byte(yaml), 0o644); err != nil {
			t.Fatalf("writing yaml: %v", err)
		}
		oldDir, err := os.Getwd()
		if err != nil {
			t.Fatalf("Getwd: %v", err)
		}
		t.Cleanup(func() { os.Chdir(oldDir) }) //nolint:errcheck
		if err := os.Chdir(dir); err != nil {
			t.Fatalf("Chdir: %v", err)
		}
	}

	tests := []struct {
		name         string
		yaml         string
		env          string
		tempEnv      string
		args         []string
		wantDisabled bool
		wantErr      bool
	}{
		{name: "enabled by default", args: []string{"--diff"}},
		{name: "yaml false disables", yaml: "use_temperature: false\n", args: []string{"--diff"}, wantDisabled: true},
		{name: "yaml true keeps enabled", yaml: "use_temperature: true\n", args: []string{"--diff"}},
		{name: "env false disables", env: "false", args: []string{"--diff"}, wantDisabled: true},
		{name: "env 0 disables", env: "0", args: []string{"--diff"}, wantDisabled: true},
		{name: "invalid env is ignored", env: "maybe", args: []string{"--diff"}},
		{name: "flag false disables", args: []string{"--diff", "--use-temperature=false"}, wantDisabled: true},
		{name: "flag true overrides env false", env: "false", args: []string{"--diff", "--use-temperature=true"}},
		{name: "flag false overrides yaml true", yaml: "use_temperature: true\n", args: []string{"--diff", "--use-temperature=false"}, wantDisabled: true},
		{name: "env true overrides yaml false", yaml: "use_temperature: false\n", env: "true", args: []string{"--diff"}},
		{name: "false with flag temperature conflicts", args: []string{"--diff", "--use-temperature=false", "--temperature", "0"}, wantErr: true},
		{name: "false with yaml temperature conflicts", yaml: "use_temperature: false\ntemperature: 0.3\n", args: []string{"--diff"}, wantErr: true},
		{name: "false with env temperature conflicts", env: "false", tempEnv: "0.3", args: []string{"--diff"}, wantErr: true},
		{name: "true with temperature is fine", args: []string{"--diff", "--use-temperature=true", "--temperature", "0.5"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.yaml != "" {
				inRepo(t, tt.yaml)
			} else {
				inRepo(t, "model: some-model\n")
			}
			os.Args = append([]string{"code-reviewer"}, tt.args...)
			t.Setenv("REVIEW_USE_TEMPERATURE", tt.env)
			t.Setenv("REVIEW_TEMPERATURE", tt.tempEnv)

			cfg, err := Load()
			if tt.wantErr {
				var ce *ConfigError
				if !errors.As(err, &ce) {
					t.Fatalf("Load() error = %v, want *ConfigError", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("Load() unexpected error: %v", err)
			}
			if cfg.DisableTemperature != tt.wantDisabled {
				t.Errorf("DisableTemperature = %v, want %v", cfg.DisableTemperature, tt.wantDisabled)
			}
		})
	}
}

// TestLoad_ResponseSchema verifies response_schema is on by default and can be
// turned off from YAML, env and flag with the usual precedence.
func TestLoad_ResponseSchema(t *testing.T) {
	oldArgs := os.Args
	t.Cleanup(func() { os.Args = oldArgs })
	t.Setenv("GOOGLE_CLOUD_PROJECT", "test-project")

	tests := []struct {
		name         string
		yaml         string
		env          string
		args         []string
		wantDisabled bool
	}{
		{name: "enabled by default", args: []string{"--diff"}},
		{name: "yaml false disables", yaml: "response_schema: false\n", args: []string{"--diff"}, wantDisabled: true},
		{name: "yaml true keeps enabled", yaml: "response_schema: true\n", args: []string{"--diff"}},
		{name: "env false disables", env: "false", args: []string{"--diff"}, wantDisabled: true},
		{name: "invalid env is ignored", env: "maybe", args: []string{"--diff"}},
		{name: "flag false disables", args: []string{"--diff", "--response-schema=false"}, wantDisabled: true},
		{name: "flag true overrides env false", env: "false", args: []string{"--diff", "--response-schema=true"}},
		{name: "flag false overrides yaml true", yaml: "response_schema: true\n", args: []string{"--diff", "--response-schema=false"}, wantDisabled: true},
		{name: "env true overrides yaml false", yaml: "response_schema: false\n", env: "true", args: []string{"--diff"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			yaml := tt.yaml
			if yaml == "" {
				yaml = "model: some-model\n"
			}
			if err := os.WriteFile(filepath.Join(dir, ".code-reviewer.yaml"), []byte(yaml), 0o644); err != nil {
				t.Fatal(err)
			}
			oldDir, err := os.Getwd()
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { os.Chdir(oldDir) }) //nolint:errcheck
			if err := os.Chdir(dir); err != nil {
				t.Fatal(err)
			}
			os.Args = append([]string{"code-reviewer"}, tt.args...)
			t.Setenv("REVIEW_RESPONSE_SCHEMA", tt.env)

			cfg, err := Load()
			if err != nil {
				t.Fatalf("Load() unexpected error: %v", err)
			}
			if cfg.DisableResponseSchema != tt.wantDisabled {
				t.Errorf("DisableResponseSchema = %v, want %v", cfg.DisableResponseSchema, tt.wantDisabled)
			}
		})
	}
}

// TestReviewSeverities_AreTheAcceptedSeverities keeps the severity enum of the
// review response schema equal to the set ParseSeverity accepts.
func TestReviewSeverities_AreTheAcceptedSeverities(t *testing.T) {
	var accepted []string
	for sev := SeverityLow; sev <= SeverityCritical; sev++ {
		accepted = append(accepted, sev.String())
	}
	got := append([]string(nil), model.ReviewSeverities...)
	sort.Strings(got)
	sort.Strings(accepted)
	if !reflect.DeepEqual(got, accepted) {
		t.Errorf("schema severities = %v, accepted severities = %v", got, accepted)
	}
	for _, s := range model.ReviewSeverities {
		if _, err := ParseSeverity(s); err != nil {
			t.Errorf("ParseSeverity(%q): %v", s, err)
		}
	}
}

func TestLoad_DismissalModePrecedenceDefaultAndValidation(t *testing.T) {
	oldArgs := os.Args
	defer func() { os.Args = oldArgs }()
	t.Setenv("GOOGLE_CLOUD_PROJECT", "test-project")
	t.Setenv("REVIEW_DISMISSAL_MODE", "")

	tmpDir := t.TempDir()
	oldDir, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd: %v", err)
	}
	defer os.Chdir(oldDir) //nolint:errcheck
	if err := os.Chdir(tmpDir); err != nil {
		t.Fatalf("Chdir: %v", err)
	}

	os.Args = []string{"code-reviewer", "--diff"}
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() err: %v", err)
	}
	if cfg.DismissalMode != DismissalModeAny {
		t.Errorf("DismissalMode = %q, want %q by default", cfg.DismissalMode, DismissalModeAny)
	}

	if err := os.WriteFile(filepath.Join(tmpDir, ".code-reviewer.yaml"), []byte("dismissal_mode: resolve_only\n"), 0o644); err != nil {
		t.Fatalf("writing yaml: %v", err)
	}
	if cfg, err = Load(); err != nil {
		t.Fatalf("Load() err: %v", err)
	}
	if cfg.DismissalMode != DismissalModeResolveOnly {
		t.Errorf("DismissalMode = %q, want %q (from YAML)", cfg.DismissalMode, DismissalModeResolveOnly)
	}

	t.Setenv("REVIEW_DISMISSAL_MODE", "any")
	if cfg, err = Load(); err != nil {
		t.Fatalf("Load() err: %v", err)
	}
	if cfg.DismissalMode != DismissalModeAny {
		t.Errorf("DismissalMode = %q, want %q (env over YAML)", cfg.DismissalMode, DismissalModeAny)
	}

	os.Args = []string{"code-reviewer", "--diff", "--dismissal-mode", "resolve_only"}
	if cfg, err = Load(); err != nil {
		t.Fatalf("Load() err: %v", err)
	}
	if cfg.DismissalMode != DismissalModeResolveOnly {
		t.Errorf("DismissalMode = %q, want %q (flag over env)", cfg.DismissalMode, DismissalModeResolveOnly)
	}

	os.Args = []string{"code-reviewer", "--diff", "--dismissal-mode", "reply"}
	if _, err = Load(); err == nil || !containsStr(err.Error(), "invalid dismissal-mode") {
		t.Errorf("err = %v, want mention of 'invalid dismissal-mode'", err)
	}
}

func TestLoad_ChunkTargetAndConcurrency(t *testing.T) {
	t.Setenv("REVIEW_CHUNK_TARGET_TOKENS", "")
	t.Setenv("REVIEW_CHUNK_CONCURRENCY", "")

	// Defaults: both off.
	cfg, err := loadWithAgentScope(t, "chunk_strategy: split\n")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ChunkTargetTokens != 0 || cfg.ChunkConcurrency != 0 {
		t.Errorf("defaults = target %d, concurrency %d, want 0, 0", cfg.ChunkTargetTokens, cfg.ChunkConcurrency)
	}

	// YAML.
	cfg, err = loadWithAgentScope(t, "chunk_strategy: split\nchunk_target_tokens: 150000\nchunk_concurrency: 4\n")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ChunkTargetTokens != 150000 || cfg.ChunkConcurrency != 4 {
		t.Errorf("yaml = target %d, concurrency %d, want 150000, 4", cfg.ChunkTargetTokens, cfg.ChunkConcurrency)
	}

	// Environment overrides YAML.
	t.Setenv("REVIEW_CHUNK_TARGET_TOKENS", "100000")
	t.Setenv("REVIEW_CHUNK_CONCURRENCY", "3")
	cfg, err = loadWithAgentScope(t, "chunk_strategy: split\nchunk_target_tokens: 150000\nchunk_concurrency: 4\n")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ChunkTargetTokens != 100000 || cfg.ChunkConcurrency != 3 {
		t.Errorf("env = target %d, concurrency %d, want 100000, 3", cfg.ChunkTargetTokens, cfg.ChunkConcurrency)
	}

	// Flags override the environment.
	cfg, err = loadWithAgentScope(t, "chunk_strategy: split\n", "--chunk-target-tokens", "50000", "--chunk-concurrency", "2")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ChunkTargetTokens != 50000 || cfg.ChunkConcurrency != 2 {
		t.Errorf("flags = target %d, concurrency %d, want 50000, 2", cfg.ChunkTargetTokens, cfg.ChunkConcurrency)
	}
}

func TestLoad_ChunkTargetAndConcurrencyValidation(t *testing.T) {
	t.Setenv("REVIEW_CHUNK_TARGET_TOKENS", "")
	t.Setenv("REVIEW_CHUNK_CONCURRENCY", "")

	tests := []struct {
		name    string
		yaml    string
		args    []string
		wantSub string
	}{
		{"negative target", "chunk_strategy: split\n", []string{"--chunk-target-tokens", "-1"}, "invalid chunk-target-tokens"},
		{"negative concurrency", "", []string{"--chunk-concurrency", "-2"}, "invalid chunk-concurrency"},
		{"target without split", "", []string{"--chunk-target-tokens", "1000"}, "requires chunk-strategy split"},
		{"concurrency without split is fine", "", []string{"--chunk-concurrency", "4"}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := loadWithAgentScope(t, tt.yaml, tt.args...)
			if tt.wantSub == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantSub) {
				t.Fatalf("err = %v, want it to contain %q", err, tt.wantSub)
			}
		})
	}
}

func TestLoad_AutoFixRemote(t *testing.T) {
	oldArgs := os.Args
	defer func() { os.Args = oldArgs }()

	setupCI := func(t *testing.T, yamlContent string) {
		t.Helper()
		t.Setenv("GOOGLE_CLOUD_PROJECT", "test-project")
		t.Setenv("CI_PROJECT_ID", "123")
		t.Setenv("CI_MERGE_REQUEST_IID", "456")
		t.Setenv("GITLAB_TOKEN", "glpat-test")
		t.Setenv("REVIEW_AUTO_FIX_REMOTE", "")
		dir := t.TempDir()
		if yamlContent != "" {
			if err := os.WriteFile(filepath.Join(dir, ".code-reviewer.yaml"), []byte(yamlContent), 0o644); err != nil {
				t.Fatalf("writing yaml: %v", err)
			}
		}
		oldDir, err := os.Getwd()
		if err != nil {
			t.Fatalf("Getwd: %v", err)
		}
		t.Cleanup(func() { os.Chdir(oldDir) }) //nolint:errcheck
		if err := os.Chdir(dir); err != nil {
			t.Fatalf("Chdir: %v", err)
		}
	}

	t.Run("default false", func(t *testing.T) {
		setupCI(t, "")
		os.Args = []string{"code-reviewer", "--ci"}
		cfg, err := Load()
		if err != nil {
			t.Fatalf("Load() unexpected error: %v", err)
		}
		if cfg.AutoFixRemote {
			t.Error("AutoFixRemote = true, want false")
		}
	})

	t.Run("yaml sets true", func(t *testing.T) {
		setupCI(t, "comment_mode: discussions\nauto_fix_remote: true\n")
		os.Args = []string{"code-reviewer", "--ci"}
		cfg, err := Load()
		if err != nil {
			t.Fatalf("Load() unexpected error: %v", err)
		}
		if !cfg.AutoFixRemote {
			t.Error("AutoFixRemote = false, want true")
		}
	})

	t.Run("env overrides yaml", func(t *testing.T) {
		setupCI(t, "comment_mode: discussions\nauto_fix_remote: false\n")
		t.Setenv("REVIEW_AUTO_FIX_REMOTE", "true")
		os.Args = []string{"code-reviewer", "--ci"}
		cfg, err := Load()
		if err != nil {
			t.Fatalf("Load() unexpected error: %v", err)
		}
		if !cfg.AutoFixRemote {
			t.Error("AutoFixRemote = false, want true")
		}
	})

	t.Run("flag overrides env", func(t *testing.T) {
		setupCI(t, "comment_mode: discussions\n")
		t.Setenv("REVIEW_AUTO_FIX_REMOTE", "false")
		os.Args = []string{"code-reviewer", "--ci", "--auto-fix-remote"}
		cfg, err := Load()
		if err != nil {
			t.Fatalf("Load() unexpected error: %v", err)
		}
		if !cfg.AutoFixRemote {
			t.Error("AutoFixRemote = false, want true")
		}
	})

	validationTests := []struct {
		name    string
		args    []string
		wantSub string
	}{
		{"requires ci mode", []string{"--diff", "--comment-mode", "discussions", "--auto-fix-remote"}, "--auto-fix-remote requires --ci mode"},
		{"rejects dry-run", []string{"--ci", "--comment-mode", "discussions", "--dry-run", "--auto-fix-remote"}, "--auto-fix-remote cannot be used with --dry-run"},
		{"requires discussions comment-mode", []string{"--ci", "--comment-mode", "notes", "--auto-fix-remote"}, "--auto-fix-remote requires --comment-mode discussions"},
		{"rejects explain", []string{"--ci", "--no-intent", "--comment-mode", "discussions", "--explain", "--auto-fix-remote"}, "--auto-fix-remote and --explain are mutually exclusive"},
		{"rejects summarize", []string{"--ci", "--no-intent", "--comment-mode", "discussions", "--summarize", "--auto-fix-remote"}, "--auto-fix-remote and --summarize are mutually exclusive"},
	}
	for _, tt := range validationTests {
		t.Run(tt.name, func(t *testing.T) {
			setupCI(t, "")
			os.Args = append([]string{"code-reviewer"}, tt.args...)
			_, err := Load()
			if err == nil || !strings.Contains(err.Error(), tt.wantSub) {
				t.Fatalf("Load() err = %v, want substring %q", err, tt.wantSub)
			}
		})
	}
}


func TestLoad_ThinkingLevel(t *testing.T) {
	tests := []struct {
		name    string
		yaml    string
		env     string
		args    []string
		want    string
		wantErr bool
	}{
		{name: "unset by default"},
		{name: "yaml", yaml: "thinking_level: low\n", want: "low"},
		{name: "yaml is case-insensitive", yaml: "thinking_level: MEDIUM\n", want: "medium"},
		{name: "env", env: "high", want: "high"},
		{name: "yaml xhigh", yaml: "thinking_level: xhigh\n", want: "xhigh"},
		{name: "env xhigh is case-insensitive", env: "XHigh", want: "xhigh"},
		{name: "flag xhigh", args: []string{"--thinking-level", "xhigh"}, want: "xhigh"},
		{name: "env is case-insensitive", env: "Minimal", want: "minimal"},
		{name: "flag", args: []string{"--thinking-level", "high"}, want: "high"},
		{name: "flag is case-insensitive", args: []string{"--thinking-level", "LOW"}, want: "low"},
		{name: "env overrides yaml", yaml: "thinking_level: low\n", env: "medium", want: "medium"},
		{name: "flag overrides env", env: "low", args: []string{"--thinking-level", "high"}, want: "high"},
		{name: "flag overrides yaml", yaml: "thinking_level: low\n", args: []string{"--thinking-level=medium"}, want: "medium"},
		{name: "invalid flag is a usage error", args: []string{"--thinking-level", "extreme"}, wantErr: true},
		{name: "invalid flag is not rescued by env", env: "low", args: []string{"--thinking-level", "extreme"}, wantErr: true},
		{name: "invalid env is ignored", env: "extreme"},
		{name: "invalid env keeps yaml", yaml: "thinking_level: low\n", env: "extreme", want: "low"},
		{name: "invalid yaml is ignored", yaml: "thinking_level: extreme\n"},
		{name: "invalid yaml keeps default", yaml: "thinking_level: extreme\n", env: "high", want: "high"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("REVIEW_THINKING_LEVEL", tt.env)
			cfg, err := loadWithAgentScope(t, tt.yaml, tt.args...)
			if tt.wantErr {
				if err == nil {
					t.Fatal("Load() succeeded, want error")
				}
				return
			}
			if err != nil {
				t.Fatalf("Load() unexpected error: %v", err)
			}
			if cfg.ThinkingLevel != tt.want {
				t.Errorf("ThinkingLevel = %q, want %q", cfg.ThinkingLevel, tt.want)
			}
		})
	}
}

func TestParseThinkingLevel(t *testing.T) {
	for _, level := range ThinkingLevels {
		got, err := ParseThinkingLevel(" " + strings.ToUpper(level) + " ")
		if err != nil || got != level {
			t.Errorf("ParseThinkingLevel(%q) = %q, %v; want %q", level, got, err, level)
		}
	}
	for _, bad := range []string{"", "none", "max", "0"} {
		if _, err := ParseThinkingLevel(bad); err == nil {
			t.Errorf("ParseThinkingLevel(%q) succeeded, want error", bad)
		}
	}
}
