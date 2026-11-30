// Package model provides the AI model integration for code review via Vertex AI.
package model

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/OpticDiff/code-reviewer/internal/retry"
	pkgmodel "github.com/OpticDiff/code-reviewer/pkg/model"
	"github.com/OpticDiff/code-reviewer/pkg/repair"
	"golang.org/x/oauth2/google"
	"google.golang.org/genai"
)

// Type aliases re-exported from pkg/model for backward compatibility.
type TokenUsage = pkgmodel.TokenUsage
type ReviewResult = pkgmodel.ReviewResult
type Finding = pkgmodel.Finding

// Provider wraps the Vertex AI genai client for code review.
type Provider struct {
	client      *genai.Client
	modelName   string
	temperature *float32              // nil = defaultTemperature.
	omitTemp    bool                  // true = send no temperature; the model's own default applies.
	thinking    *genai.ThinkingConfig // nil = send no thinking config.
	schema      bool                  // true = the review call carries ReviewResponseSchema.
	proxied     bool                  // true when routed through an explicit proxyURL.
	trace       *TraceMetadata        // Candela trace/attribution headers (sent only when proxied).
}

// defaultTemperature is the sampling temperature used for review calls
// unless overridden with SetTemperature.
const defaultTemperature float32 = 0.2

// SetTemperature overrides the sampling temperature for review calls.
func (p *Provider) SetTemperature(t float32) { p.temperature = &t }

// OmitTemperature makes the provider send no temperature at all, leaving the
// model's own default in effect. It takes precedence over SetTemperature.
func (p *Provider) OmitTemperature() { p.omitTemp = true }

// EnableResponseSchema makes the review call send ReviewResponseSchema for
// Gemini models, so the API constrains the answer to the shape the built-in
// review prompt asks for. Non-Gemini models (e.g., Model Garden) rely on
// prompt-instructed JSON. The summary and explain calls never carry it. Leave
// it off when the system prompt defines a different output shape, such as a
// custom prompt does.
func (p *Provider) EnableResponseSchema() { p.schema = true }

// SetThinkingLevel makes every request carry a ThinkingConfig with the given
// level (minimal, low, medium or high, case-insensitive). An empty or
// unrecognized level leaves requests without one.
func (p *Provider) SetThinkingLevel(level string) { p.thinking = ThinkingConfigFor(level) }

// SetTraceMetadata configures Candela trace/attribution headers (only emitted when proxied).
func (p *Provider) SetTraceMetadata(m *TraceMetadata) { p.trace = m }

// ProxyTraceMetadata returns the TraceMetadata if requests route via an explicit
// proxyURL, or nil when calling Vertex AI directly.
func (p *Provider) ProxyTraceMetadata() *TraceMetadata {
	if !p.proxied {
		return nil
	}
	return p.trace
}

// ThinkingConfig returns the thinking config sent with requests, or nil when none is.
func (p *Provider) ThinkingConfig() *genai.ThinkingConfig { return p.thinking }

// ThinkingConfigFor returns the ThinkingConfig for a thinking level, or nil
// when level is empty or not one of minimal, low, medium, high. The level is
// passed through as given; the model decides whether it accepts it.
func ThinkingConfigFor(level string) *genai.ThinkingConfig {
	var l genai.ThinkingLevel
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "minimal":
		l = genai.ThinkingLevelMinimal
	case "low":
		l = genai.ThinkingLevelLow
	case "medium":
		l = genai.ThinkingLevelMedium
	case "high":
		l = genai.ThinkingLevelHigh
	default:
		return nil
	}
	return &genai.ThinkingConfig{ThinkingLevel: l}
}

// temperatureConfig returns the temperature to send, or nil to send none.
func (p *Provider) temperatureConfig() *float32 {
	if p.omitTemp {
		return nil
	}
	if p.temperature != nil {
		return genai.Ptr(*p.temperature)
	}
	return genai.Ptr(defaultTemperature)
}

// GenaiClient returns the underlying genai.Client for multi-turn use (e.g., agent loop).
func (p *Provider) GenaiClient() *genai.Client { return p.client }

// ModelName returns the configured model name.
func (p *Provider) ModelName() string { return p.modelName }

// NewProvider creates a new model provider using Vertex AI with ADC.
// If proxyURL is non-empty, model calls are routed through that URL
// (e.g., a Candela observability proxy).
func NewProvider(ctx context.Context, project, location, modelName, proxyURL string) (*Provider, error) {
	clientCfg := &genai.ClientConfig{
		Project:  project,
		Location: location,
		Backend:  genai.BackendVertexAI,
	}
	if proxyURL != "" {
		adcClient, err := google.DefaultClient(ctx, "https://www.googleapis.com/auth/cloud-platform")
		if err != nil {
			return nil, fmt.Errorf("creating Vertex AI HTTP client: %w", err)
		}
		clientCfg.HTTPClient = newNoRedirectClient(adcClient)
		clientCfg.HTTPOptions = genai.HTTPOptions{BaseURL: proxyURL}
	}

	client, err := genai.NewClient(ctx, clientCfg)
	if err != nil {
		return nil, fmt.Errorf("creating genai client: %w", err)
	}

	return &Provider{
		client:    client,
		modelName: modelName,
		proxied:   proxyURL != "",
	}, nil
}

// newNoRedirectClient clones hc with a CheckRedirect policy that refuses HTTP
// redirects so proxy attribution and trace headers are never forwarded to an
// unvalidated destination.
func newNoRedirectClient(hc *http.Client) *http.Client {
	if hc == nil {
		hc = &http.Client{}
	}
	clone := *hc
	clone.CheckRedirect = func(_ *http.Request, _ []*http.Request) error {
		return fmt.Errorf("redirects are not followed for model API calls")
	}
	return &clone
}

// Review sends a diff to the model for review and returns structured findings.
func (p *Provider) Review(ctx context.Context, systemPrompt, userPrompt string) (*ReviewResult, error) {
	var schema *genai.Schema
	if p.schema && isGeminiModel(p.modelName) {
		schema = ReviewResponseSchema()
	}
	text, usage, truncated, err := p.generateWithSchema(ctx, systemPrompt, userPrompt, schema)
	if err != nil {
		return nil, err
	}

	// Parse JSON response. The parser also reads fenced and prose-wrapped JSON,
	// which a model may still return when no schema was sent.
	review, err := parseReviewJSON(text)
	if err != nil {
		return nil, fmt.Errorf("parsing model response: %w (raw: %s)", err, truncate(text, 500))
	}

	review.Usage = usage
	review.Truncated = truncated
	return review, nil
}

// generateRaw sends a prompt to the model and returns the raw text response
// along with token usage. This is the shared core used by both Review and Summarize.
func (p *Provider) generateRaw(ctx context.Context, systemPrompt, userPrompt string) (string, *TokenUsage, bool, error) {
	return p.generateWithSchema(ctx, systemPrompt, userPrompt, nil)
}

// generateWithSchema is generateRaw with an optional response schema.
// Both ResponseMIMEType and ResponseSchema are sent only for Gemini models;
// non-Gemini Model Garden models rely on prompt-instructed JSON. No tools and
// no tool config are ever set: the answer is plain constrained text, so the
// model has no function to call (see agentResponseSchema for the
// MALFORMED_FUNCTION_CALL case this avoids).
func (p *Provider) generateWithSchema(ctx context.Context, systemPrompt, userPrompt string, schema *genai.Schema) (string, *TokenUsage, bool, error) {
	config := &genai.GenerateContentConfig{
		SystemInstruction: genai.NewContentFromText(systemPrompt, genai.RoleUser),
		Temperature:       p.temperatureConfig(),
		ThinkingConfig:    p.thinking,
	}

	// Gemini models support native JSON mode and optional response schema.
	if isGeminiModel(p.modelName) {
		config.ResponseMIMEType = "application/json"
		if schema != nil {
			config.ResponseSchema = schema
		}
	}
	if p.proxied && p.trace != nil {
		if hdrs := p.trace.Headers(ctx); len(hdrs) > 0 {
			config.HTTPOptions = &genai.HTTPOptions{Headers: hdrs}
		}
	}

	var result *genai.GenerateContentResponse
	var genErr error

	retryOpts := retry.DefaultOptions()
	retryOpts.RetryIf = func(err error) bool {
		errStr := strings.ToLower(err.Error())
		return strings.Contains(errStr, "429") ||
			strings.Contains(errStr, "503") ||
			strings.Contains(errStr, "502") ||
			strings.Contains(errStr, "504") ||
			strings.Contains(errStr, "rate") ||
			strings.Contains(errStr, "unavailable") ||
			strings.Contains(errStr, "overloaded") ||
			strings.Contains(errStr, "temporarily")
	}

	if err := retry.Do(ctx, "model call", func() error {
		result, genErr = p.client.Models.GenerateContent(ctx, p.modelName, []*genai.Content{genai.NewContentFromText(userPrompt, genai.RoleUser)}, config)
		return genErr
	}, retryOpts); err != nil {
		return "", nil, false, fmt.Errorf("generating content: %w", err)
	}

	text := extractText(result)
	if text == "" {
		return "", nil, false, fmt.Errorf("empty response from model")
	}

	var truncated bool
	if len(result.Candidates) > 0 {
		truncated = result.Candidates[0].FinishReason == genai.FinishReasonMaxTokens
	}

	return text, UsageFromMetadata(result.UsageMetadata), truncated, nil
}

// UsageFromMetadata converts the usage metadata of a genai response. It
// returns nil when the response carried none. The cached-content count is a
// subset of InputTokens, and ThoughtsTokenCount is included in OutputTokens
// (CandidatesTokenCount + ThoughtsTokenCount) to match OpenAI-compatible
// endpoints and Candela; absent counts are zero.
func UsageFromMetadata(m *genai.GenerateContentResponseUsageMetadata) *TokenUsage {
	if m == nil {
		return nil
	}
	return &TokenUsage{
		InputTokens:       int64(m.PromptTokenCount),
		CachedInputTokens: int64(m.CachedContentTokenCount),
		OutputTokens:      int64(m.CandidatesTokenCount) + int64(m.ThoughtsTokenCount),
		ThinkingTokens:    int64(m.ThoughtsTokenCount),
		TotalTokens:       int64(m.TotalTokenCount),
	}
}

// Close releases resources held by the provider.
func (p *Provider) Close() {
	// genai client doesn't have a Close method currently,
	// but we keep this for forward compatibility.
}

func isGeminiModel(model string) bool {
	return strings.HasPrefix(model, "gemini-")
}

func extractText(result *genai.GenerateContentResponse) string {
	if result == nil || len(result.Candidates) == 0 {
		return ""
	}
	candidate := result.Candidates[0]
	if candidate.Content == nil || len(candidate.Content.Parts) == 0 {
		return ""
	}

	var sb strings.Builder
	for _, part := range candidate.Content.Parts {
		if part.Text != "" {
			sb.WriteString(part.Text)
		}
	}
	return sb.String()
}

func parseReviewJSON(text string) (*ReviewResult, error) {
	repaired, _ := repair.RepairJSON(text)
	if !repair.RepairedAcceptable(text, repaired) {
		repaired = text
	}
	cleaned := cleanJSONText(repaired)

	var result ReviewResult
	if err := json.Unmarshal([]byte(cleaned), &result); err != nil {
		return nil, fmt.Errorf("could not parse model response as JSON: %w", err)
	}

	for i := range result.Findings {
		f := &result.Findings[i]
		if f.EndLine != 0 && f.EndLine < f.Line {
			f.EndLine = 0 // Invalid range, fall back to single-line
		}
	}

	return &result, nil
}

// cleanJSONText strips markdown code fences and extracts the JSON object
// from model output. Used by both parseReviewJSON and parseSummaryJSON.
func cleanJSONText(text string) string {
	text = strings.TrimSpace(text)

	// Try as-is first.
	if json.Valid([]byte(text)) {
		return text
	}

	// Strip markdown code fences (case-insensitive).
	lower := strings.ToLower(text)
	if strings.HasPrefix(lower, "```json") {
		text = text[7:] // len("```json") == 7
	} else if strings.HasPrefix(lower, "```") {
		text = text[3:]
	}
	if idx := strings.LastIndex(text, "```"); idx >= 0 {
		text = text[:idx]
	}
	text = strings.TrimSpace(text)

	if json.Valid([]byte(text)) {
		return text
	}

	// Fallback: extract JSON object by finding first '{' and last '}'.
	start := strings.Index(text, "{")
	end := strings.LastIndex(text, "}")
	if start >= 0 && end > start {
		candidate := text[start : end+1]
		if json.Valid([]byte(candidate)) {
			return candidate
		}
	}

	return text
}

func truncate(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "..."
}
