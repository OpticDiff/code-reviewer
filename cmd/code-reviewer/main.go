package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"time"

	"github.com/OpticDiff/code-reviewer/v2/internal/cache"
	"github.com/OpticDiff/code-reviewer/v2/internal/config"
	ctxpkg "github.com/OpticDiff/code-reviewer/v2/internal/context"
	gh "github.com/OpticDiff/code-reviewer/v2/internal/github"
	"github.com/OpticDiff/code-reviewer/v2/internal/gitlab"
	"github.com/OpticDiff/code-reviewer/v2/internal/hook"
	"github.com/OpticDiff/code-reviewer/v2/internal/initcmd"
	"github.com/OpticDiff/code-reviewer/v2/internal/model"
	"github.com/OpticDiff/code-reviewer/v2/internal/reviewer"
)

// version is set at build time via -ldflags "-X main.version=...".
var version = "dev"

func main() {
	// Handle --version before any other setup.
	for _, arg := range os.Args[1:] {
		if arg == "--version" || arg == "-version" {
			fmt.Println("code-reviewer", version)
			os.Exit(0)
		}
	}

	// Handle "hook" subcommand before config.Load() since it doesn't need model config.
	if len(os.Args) >= 2 && os.Args[1] == "hook" {
		if err := runHook(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			os.Exit(1)
		}
		os.Exit(0)
	}

	// Handle "init" subcommand — interactive config generator.
	if len(os.Args) >= 2 && os.Args[1] == "init" {
		if err := runInit(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			os.Exit(1)
		}
		os.Exit(0)
	}

	if len(os.Args) >= 2 && os.Args[1] == "cache" {
		if err := runCache(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			os.Exit(1)
		}
		os.Exit(0)
	}

	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{
		Level: slog.LevelInfo,
	})))

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()

	// Bound provider initialization so CI doesn't hang on auth issues.
	initCtx, initCancel := context.WithTimeout(ctx, 30*time.Second)
	defer initCancel()

	exitCode, err := run(ctx, initCtx)
	if err != nil {
		var cfgErr *config.ConfigError
		var infraErr *config.InfraError
		switch {
		case errors.As(err, &cfgErr):
			slog.Error("configuration error", "error", err)
			os.Exit(2)
		case errors.As(err, &infraErr):
			slog.Error("infrastructure error", "error", err)
			os.Exit(3)
		default:
			slog.Error("fatal", "error", err)
			os.Exit(3) // Unknown errors treated as infrastructure failures.
		}
	}
	os.Exit(exitCode)
}

// vertexProviderOptions returns the request settings every Vertex AI provider
// (single model or each consensus model) receives from the configuration.
func vertexProviderOptions(cfg *config.Config) []func(*model.Provider) {
	var opts []func(*model.Provider)
	if cfg.Temperature != nil {
		t := float32(*cfg.Temperature)
		opts = append(opts, func(p *model.Provider) { p.SetTemperature(t) })
	}
	if cfg.DisableTemperature {
		opts = append(opts, (*model.Provider).OmitTemperature)
	}
	if cfg.ThinkingLevel != "" {
		level := cfg.ThinkingLevel
		opts = append(opts, func(p *model.Provider) { p.SetThinkingLevel(level) })
	}
	if useResponseSchema(cfg) {
		opts = append(opts, (*model.Provider).EnableResponseSchema)
	}
	return opts
}

// httpProviderOptions returns the request settings every --api-url HTTP provider
// (single model or each consensus model) receives from the configuration.
func httpProviderOptions(cfg *config.Config) []func(*model.HTTPProvider) {
	var opts []func(*model.HTTPProvider)
	if cfg.Temperature != nil {
		t := float32(*cfg.Temperature)
		opts = append(opts, func(p *model.HTTPProvider) { p.SetTemperature(t) })
	}
	if cfg.DisableTemperature {
		opts = append(opts, (*model.HTTPProvider).OmitTemperature)
	}
	if useResponseSchema(cfg) {
		opts = append(opts, (*model.HTTPProvider).EnableResponseSchema)
	}
	return opts
}

func buildTraceMetadata(cfg *config.Config) *model.TraceMetadata {
	if cfg.ProxyURL == "" && cfg.APIURL == "" {
		return nil
	}
	sessionRaw := "local"
	if cfg.CIMergeRequestID != "" {
		prefix := "mr"
		if cfg.Platform == "github" {
			prefix = "pr"
		}
		if cfg.CIProjectID != "" {
			sessionRaw = prefix + "-" + cfg.CIProjectID + "-" + cfg.CIMergeRequestID
		} else {
			sessionRaw = prefix + "-" + cfg.CIMergeRequestID
		}
	}
	isCI := cfg.CIMergeRequestID != "" || os.Getenv("CI") != ""
	return model.NewTraceMetadata(sessionRaw, cfg.Profile, isCI)
}

// useResponseSchema reports whether review calls are constrained with the
// built-in response schema (on both Vertex AI Gemini and --api-url endpoints).
// A custom prompt defines its own output shape in prose, which a schema for the
// built-in shape would override, so it omits the schema; --response-schema=false
// does the same for the built-in prompt (Gemini requests still retain JSON MIME
// mode in generateWithSchema).
func useResponseSchema(cfg *config.Config) bool {
	if cfg.DisableResponseSchema {
		return false
	}
	if cfg.CustomPrompt != "" {
		slog.Info("response schema not sent: a custom prompt defines its own output shape")
		return false
	}
	return true
}

func run(ctx, initCtx context.Context) (int, error) {
	cfg, err := config.Load()
	if err != nil {
		return 0, &config.ConfigError{Err: fmt.Errorf("configuration: %w", err)}
	}
	cfg.Version = version

	slog.Info("code-reviewer starting",
		"version", version,
		"mode", cfg.Mode(),
		"profile", cfg.Profile,
		"model", cfg.Model,
		"focus", cfg.Focus,
		"min_severity", cfg.MinSeverity.String(),
		"chunk_strategy", cfg.ChunkStrategy,
		"chunk_target_tokens", cfg.ChunkTargetTokens,
		"chunk_concurrency", cfg.ChunkConcurrency,
		"auto_fix_remote", cfg.AutoFixRemote,
		"dry_run", cfg.DryRun,
		"proxy_enabled", cfg.ProxyURL != "",
		"review_md", cfg.ReviewMD != "",
	)

	// Create model provider(s).
	var modelProvider reviewer.ModelReviewer
	if cfg.APIURL != "" {
		if err := validateHTTPURL(cfg.APIURL, cfg.APIKey); err != nil {
			return 0, err
		}
	}

	if cfg.ThinkingLevel != "" && cfg.APIURL != "" {
		slog.Warn("thinking level is not sent to --api-url endpoints; ignoring", "thinking_level", cfg.ThinkingLevel)
	}

	traceMeta := buildTraceMetadata(cfg)
	vertexOpts := vertexProviderOptions(cfg)
	httpOpts := httpProviderOptions(cfg)
	if traceMeta != nil {
		vertexOpts = append(vertexOpts, func(p *model.Provider) { p.SetTraceMetadata(traceMeta) })
		httpOpts = append(httpOpts, func(p *model.HTTPProvider) { p.SetTraceMetadata(traceMeta) })
	}

	if len(cfg.Models) > 1 {
		// Multi-model consensus mode.
		threshold := cfg.ConsensusThreshold
		if threshold < 1 {
			threshold = 2 // Default: 2 models must agree.
		}
		if threshold > len(cfg.Models) {
			threshold = len(cfg.Models)
		}
		slog.Info("multi-model consensus mode",
			"models", cfg.Models,
			"threshold", threshold,
		)
		if cfg.APIURL != "" {
			slog.Info("using HTTP providers for consensus", "api_url", cfg.APIURL)
			providers := make([]model.ReviewProvider, 0, len(cfg.Models))
			for _, m := range cfg.Models {
				p, err := model.NewHTTPProvider(cfg.APIURL, cfg.APIKey, m)
				if err != nil {
					return 0, &config.InfraError{Err: fmt.Errorf("creating HTTP provider for %s: %w", m, err)}
				}
				for _, opt := range httpOpts {
					opt(p)
				}
				providers = append(providers, p)
			}
			modelProvider = model.NewMultiProviderFromReviewers(providers, threshold)
		} else {
			mp, err := model.NewMultiProvider(initCtx, cfg.GCPProject, cfg.GCPLocation, cfg.Models, threshold, cfg.ProxyURL, vertexOpts...)
			if err != nil {
				return 0, wrapProviderError(err)
			}
			modelProvider = mp
		}
	} else if cfg.APIURL != "" {
		// HTTP provider: any OpenAI-compatible endpoint.
		slog.Info("using HTTP provider", "api_url", cfg.APIURL, "model", cfg.Model)
		provider, err := model.NewHTTPProvider(cfg.APIURL, cfg.APIKey, cfg.Model)
		if err != nil {
			return 0, &config.InfraError{Err: fmt.Errorf("creating HTTP provider: %w", err)}
		}
		for _, opt := range httpOpts {
			opt(provider)
		}
		modelProvider = provider
	} else {
		provider, err := model.NewProvider(initCtx, cfg.GCPProject, cfg.GCPLocation, cfg.Model, cfg.ProxyURL)
		if err != nil {
			return 0, wrapProviderError(err)
		}
		for _, opt := range vertexOpts {
			opt(provider)
		}
		modelProvider = provider
	}
	defer modelProvider.Close()

	vcsClient := newVCSClient(cfg)

	// Create context provider for repo-aware reviews.
	var ctxProvider ctxpkg.Provider
	if !cfg.DisableContext {
		ctxProvider = ctxpkg.NewDefaultProvider()
		slog.Info("repo-aware context discovery enabled")
	}

	rev := reviewer.NewWithContext(cfg, modelProvider, vcsClient, ctxProvider)

	// Wire agent loop chatter when --agent is enabled.
	if cfg.AgentLoop {
		switch p := modelProvider.(type) {
		case *model.Provider:
			chatter := &reviewer.GenaiChatter{
				Client:    p.GenaiClient(),
				ModelName: p.ModelName(),
				Trace:     p.ProxyTraceMetadata(),
			}
			rev.SetChatter(chatter)
			slog.Info("agent refinement loop enabled", "model", p.ModelName(), "provider", "vertex-ai")
		case *model.HTTPProvider:
			rev.SetChatter(model.NewHTTPChatter(p))
			slog.Info("agent refinement loop enabled", "provider", "http")
		default:
			slog.Warn("--agent not supported for multi-model consensus; agent loop disabled")
		}
	}

	var exitCode int
	if cfg.Explain {
		exitCode, err = rev.RunExplain(ctx)
	} else if cfg.Summarize {
		exitCode, err = rev.RunSummary(ctx)
	} else {
		exitCode, err = rev.Run(ctx)
	}
	if err != nil {
		return 0, err
	}

	if exitCode > 0 {
		slog.Info(fmt.Sprintf("review complete: %d finding(s)", exitCode))
		return 1, nil
	}

	slog.Info("review complete: no findings")
	return 0, nil
}

// wrapProviderError detects authentication errors and adds actionable
// remediation guidance. Used for both single-model and multi-model paths.
func wrapProviderError(err error) error {
	errMsg := strings.ToLower(err.Error())
	if strings.Contains(errMsg, "credentials") ||
		strings.Contains(errMsg, "oauth2") ||
		strings.Contains(errMsg, "authentication") {
		return &config.InfraError{Err: fmt.Errorf(
			"vertex AI authentication failed: %w\n\n"+
				"To fix, set up Application Default Credentials:\n"+
				"  Local:  gcloud auth application-default login\n"+
				"  CI/CD:  Use Workload Identity Federation or set GOOGLE_APPLICATION_CREDENTIALS",
			err)}
	}
	return &config.InfraError{Err: fmt.Errorf("initializing model provider: %w", err)}
}

// runHook dispatches hook subcommands.
func runHook(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: code-reviewer hook <install|uninstall>")
	}
	switch args[0] {
	case "install":
		return hook.Install()
	case "uninstall":
		return hook.Uninstall()
	default:
		return fmt.Errorf("unknown hook command: %q (valid: install, uninstall)", args[0])
	}
}

// runInit dispatches the init subcommand.
func runInit(args []string) error {
	var opts initcmd.Options
	for _, arg := range args {
		switch arg {
		case "--yes", "-y":
			opts.Yes = true
		case "--force":
			opts.Force = true
		default:
			return fmt.Errorf("unknown init flag: %q (valid: --yes/-y, --force)", arg)
		}
	}
	return initcmd.Run(opts)
}

func runCache(args []string) error {
	var cacheDir string
	var subCmd string
	for i := 0; i < len(args); i++ {
		if args[i] == "--cache-dir" {
			if i+1 >= len(args) || strings.HasPrefix(args[i+1], "-") {
				return fmt.Errorf("--cache-dir requires a value")
			}
			cacheDir = args[i+1]
			i++
		} else if strings.HasPrefix(args[i], "--cache-dir=") {
			cacheDir = strings.TrimPrefix(args[i], "--cache-dir=")
		} else if strings.HasPrefix(args[i], "-") {
			return fmt.Errorf("unknown cache flag: %q", args[i])
		} else if subCmd == "" {
			subCmd = args[i]
		} else {
			return fmt.Errorf("unexpected cache argument: %q", args[i])
		}
	}

	if cacheDir == "" {
		cacheDir = os.Getenv("REVIEW_CACHE_DIR")
	}

	if subCmd == "" {
		return fmt.Errorf("usage: code-reviewer cache <clear|stats>")
	}

	c, err := cache.New(cacheDir, 0)
	if err != nil {
		return fmt.Errorf("initializing cache: %w", err)
	}

	switch subCmd {
	case "clear":
		if err := c.Clear(); err != nil {
			return fmt.Errorf("clearing cache: %w", err)
		}
		fmt.Println("Cache cleared.")
		return nil
	case "stats":
		entries, size, oldest, err := c.Stats()
		if err != nil {
			return fmt.Errorf("getting cache stats: %w", err)
		}
		fmt.Printf("Cache directory: %s\n", c.Dir)
		fmt.Printf("Entries:         %d\n", entries)
		fmt.Printf("Total size:      %s\n", formatSize(size))
		if entries > 0 {
			fmt.Printf("Oldest entry:    %s\n", oldest.Format("2006-01-02 15:04:05"))
		}
		return nil
	default:
		return fmt.Errorf("unknown cache command: %q (valid: clear, stats)", subCmd)
	}
}

func formatSize(bytes int64) string {
	const unit = 1024
	if bytes < unit {
		return fmt.Sprintf("%d B", bytes)
	}
	div, exp := int64(unit), 0
	for n := bytes / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(bytes)/float64(div), "KMGTPE"[exp])
}

// validateHTTPURL ensures that credentialed HTTP endpoints use HTTPS
// unless targeting a local loopback interface (localhost / 127.0.0.1 / ::1).
func validateHTTPURL(rawURL, apiKey string) error {
	u, err := url.Parse(rawURL)
	if err != nil {
		return fmt.Errorf("invalid API URL %q: %w", rawURL, err)
	}
	if apiKey != "" && u.Scheme == "http" {
		host := u.Hostname()
		if host != "localhost" && host != "127.0.0.1" && host != "::1" {
			return fmt.Errorf("insecure HTTP endpoint %q with API key: credentials must be transmitted over HTTPS (or use localhost for local testing)", rawURL)
		}
	}
	return nil
}

// newVCSClient returns the platform client for CI mode, or nil outside it.
// Dry-run needs the client too, to read the merge request; the reviewer gates
// every write on !DryRun. It returns the interface type so nil stays an
// untyped nil (not a typed nil *gitlab.Client, which would pass nil checks).
func newVCSClient(cfg *config.Config) reviewer.VCSClient {
	if !cfg.CIMode {
		return nil
	}
	var client reviewer.VCSClient
	switch cfg.Platform {
	case "github":
		client = gh.NewClient(cfg.GitHubBaseURL, cfg.GitHubToken)
		slog.Info("using GitHub VCS client", "base_url", cfg.GitHubBaseURL)
	default:
		client = gitlab.NewClient(cfg.GitLabBaseURL, cfg.GitLabToken)
	}
	// Set profile for comment marker isolation.
	if cfg.Profile != "all" {
		client.SetProfile(cfg.Profile)
	}
	return client
}
