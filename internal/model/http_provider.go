package model

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/OpticDiff/code-reviewer/v2/internal/retry"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
)

// maxResponseBytes caps the response body read to prevent OOM from malicious servers.
const maxResponseBytes = 10 * 1024 * 1024 // 10 MB

// httpStatusError captures the HTTP status code for reliable retry classification.
type httpStatusError struct {
	StatusCode int
	Body       string
	Endpoint   string
}

func (e *httpStatusError) Error() string {
	return fmt.Sprintf("HTTP %d from %s: %s", e.StatusCode, e.Endpoint, e.Body)
}

// HTTPProvider implements ModelReviewer using the OpenAI-compatible
// Chat Completions API (/v1/chat/completions). Works with any server
// that speaks this format: vLLM, Ollama, TGI, llama.cpp,
// OpenAI-compatible proxies, Cloud Run + Gemma, Vertex AI OpenAI-compat, etc.
type HTTPProvider struct {
	baseURL     string
	apiKey      string
	tokenSource oauth2.TokenSource // GCP ADC (used when apiKey is empty)
	modelName   string
	httpClient  *http.Client
	temperature *float32       // nil = defaultTemperature.
	omitTemp    bool           // true = send no temperature; the model's own default applies.
	schema      bool           // true = the review call carries reviewResponseFormat.
	trace       *TraceMetadata // optional proxy trace/attribution headers.
}

// SetTraceMetadata configures proxy trace/attribution headers for requests.
func (p *HTTPProvider) SetTraceMetadata(m *TraceMetadata) { p.trace = m }

// SetTemperature overrides the sampling temperature for review calls.
func (p *HTTPProvider) SetTemperature(t float32) { p.temperature = &t }

// OmitTemperature makes the provider send no temperature at all, leaving the
// model's own default in effect. It takes precedence over SetTemperature.
func (p *HTTPProvider) OmitTemperature() { p.omitTemp = true }

// EnableResponseSchema makes the review call send a strict json_schema
// response_format derived from ReviewResponseSchema. The summary and explain
// calls never carry it. Leave it off for custom prompts or servers that reject
// response_format.
func (p *HTTPProvider) EnableResponseSchema() { p.schema = true }

// temperatureConfig returns the temperature to send, or nil to omit the field.
func (p *HTTPProvider) temperatureConfig() *float32 {
	if p.omitTemp {
		return nil
	}
	t := defaultTemperature
	if p.temperature != nil {
		t = *p.temperature
	}
	return &t
}

// NewHTTPProvider creates a provider that talks to any OpenAI-compatible endpoint.
// baseURL should be the root URL (e.g., "http://localhost:11434/v1" or
// "https://gemma-xyz.run.app/v1"). The /chat/completions path is appended automatically.
//
// Auth strategy (in order):
//  1. If apiKey is non-empty, uses static Bearer token.
//  2. If GOOGLE_APPLICATION_CREDENTIALS is set, uses auto-refreshing GCP ADC tokens.
//  3. No auth header (for local endpoints like Ollama).
func NewHTTPProvider(baseURL, apiKey, modelName string) (*HTTPProvider, error) {
	if baseURL == "" {
		return nil, fmt.Errorf("--api-url is required for HTTP provider")
	}
	if modelName == "" {
		return nil, fmt.Errorf("--model is required for HTTP provider")
	}

	// Normalize: strip trailing slash, ensure no /chat/completions suffix.
	baseURL = strings.TrimRight(baseURL, "/")
	baseURL = strings.TrimSuffix(baseURL, "/chat/completions")

	p := &HTTPProvider{
		baseURL:   baseURL,
		apiKey:    apiKey,
		modelName: modelName,
		httpClient: &http.Client{
			Timeout: 5 * time.Minute, // LLM calls can be slow on large diffs.
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
				return fmt.Errorf("redirects are not followed for model API calls")
			},
		},
	}

	// If no static API key, try GCP ADC for auto-refreshing tokens.
	if apiKey == "" && os.Getenv("GOOGLE_APPLICATION_CREDENTIALS") != "" {
		ts, err := google.DefaultTokenSource(context.Background(),
			"https://www.googleapis.com/auth/cloud-platform")
		if err != nil {
			slog.Warn("GCP ADC available but token source failed, proceeding without auth",
				"error", err)
		} else {
			p.tokenSource = ts
			slog.Info("HTTP provider using GCP ADC for authentication")
		}
	}

	return p, nil
}

// chatRequest is the OpenAI Chat Completions request format.
type chatRequest struct {
	Model          string              `json:"model"`
	Messages       []chatMessage       `json:"messages"`
	Temperature    *float32            `json:"temperature,omitempty"` // nil is omitted; a pointer to 0 is still sent.
	ResponseFormat *chatResponseFormat `json:"response_format,omitempty"`
}

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// chatUsage is the usage object of a chat completion. The detail objects are
// optional: servers that do not report them leave the counts at zero.
type chatUsage struct {
	PromptTokens        int64 `json:"prompt_tokens"`
	CompletionTokens    int64 `json:"completion_tokens"`
	TotalTokens         int64 `json:"total_tokens"`
	PromptTokensDetails *struct {
		CachedTokens int64 `json:"cached_tokens"`
	} `json:"prompt_tokens_details"`
	CompletionTokensDetails *struct {
		ReasoningTokens int64 `json:"reasoning_tokens"`
	} `json:"completion_tokens_details"`
}

// cachedTokens returns usage.prompt_tokens_details.cached_tokens, or 0.
func (u *chatUsage) cachedTokens() int64 {
	if u == nil || u.PromptTokensDetails == nil {
		return 0
	}
	return u.PromptTokensDetails.CachedTokens
}

// reasoningTokens returns usage.completion_tokens_details.reasoning_tokens, or 0.
func (u *chatUsage) reasoningTokens() int64 {
	if u == nil || u.CompletionTokensDetails == nil {
		return 0
	}
	return u.CompletionTokensDetails.ReasoningTokens
}

// tokenUsage converts the usage object; a nil usage converts to nil.
func (u *chatUsage) tokenUsage() *TokenUsage {
	if u == nil {
		return nil
	}
	return &TokenUsage{
		InputTokens:       u.PromptTokens,
		CachedInputTokens: u.cachedTokens(),
		OutputTokens:      u.CompletionTokens,
		ThinkingTokens:    u.reasoningTokens(),
		TotalTokens:       u.TotalTokens,
	}
}

// chatResponse is the OpenAI Chat Completions response format.
type chatResponse struct {
	Choices []struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Usage *chatUsage `json:"usage"`
}

// Review sends a diff to the model for review and returns structured findings.
func (p *HTTPProvider) Review(ctx context.Context, systemPrompt, userPrompt string) (*ReviewResult, error) {
	var rf *chatResponseFormat
	if p.schema {
		rf = reviewResponseFormat()
	}
	text, usage, truncated, err := p.generateWithFormat(ctx, systemPrompt, userPrompt, rf)
	if err != nil {
		return nil, err
	}

	review, err := parseReviewJSON(text)
	if err != nil {
		return nil, fmt.Errorf("parsing model response: %w (raw: %s)", err, truncate(text, 500))
	}

	review.Usage = usage
	review.Truncated = truncated
	return review, nil
}

// generateRaw sends a prompt via the OpenAI-compatible API and returns the raw
// text response along with token usage. Used by both Summarize and Explain.
func (p *HTTPProvider) generateRaw(ctx context.Context, systemPrompt, userPrompt string) (string, *TokenUsage, bool, error) {
	return p.generateWithFormat(ctx, systemPrompt, userPrompt, nil)
}

func (p *HTTPProvider) generateWithFormat(ctx context.Context, systemPrompt, userPrompt string, rf *chatResponseFormat) (string, *TokenUsage, bool, error) {
	reqBody := chatRequest{
		Model: p.modelName,
		Messages: []chatMessage{
			{Role: "system", Content: systemPrompt},
			{Role: "user", Content: userPrompt},
		},
		Temperature:    p.temperatureConfig(),
		ResponseFormat: rf,
	}

	payload, err := json.Marshal(reqBody)
	if err != nil {
		return "", nil, false, fmt.Errorf("marshaling request: %w", err)
	}

	endpoint := p.baseURL + "/chat/completions"
	var respBody []byte

	retryOpts := retry.DefaultOptions()
	retryOpts.RetryIf = func(err error) bool {
		var statusErr *httpStatusError
		if errors.As(err, &statusErr) {
			switch statusErr.StatusCode {
			case 429, 502, 503, 504:
				return true
			}
		}
		errStr := strings.ToLower(err.Error())
		return strings.Contains(errStr, "unavailable") ||
			strings.Contains(errStr, "overloaded") ||
			strings.Contains(errStr, "temporarily")
	}

	if err := retry.Do(ctx, "http model call", func() error {
		req, reqErr := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
		if reqErr != nil {
			return fmt.Errorf("creating request: %w", reqErr)
		}

		req.Header.Set("Content-Type", "application/json")
		if p.trace != nil {
			MergeHTTPHeaders(req.Header, p.trace.Headers(ctx))
		}
		if p.apiKey != "" {
			req.Header.Set("Authorization", "Bearer "+p.apiKey)
		} else if p.tokenSource != nil {
			tok, tokErr := p.tokenSource.Token()
			if tokErr != nil {
				return fmt.Errorf("obtaining GCP access token: %w", tokErr)
			}
			req.Header.Set("Authorization", "Bearer "+tok.AccessToken)
		}

		resp, doErr := p.httpClient.Do(req)
		if doErr != nil {
			return fmt.Errorf("HTTP request failed: %w", doErr)
		}
		defer func() { _ = resp.Body.Close() }()

		respBody, err = io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
		if err != nil {
			return fmt.Errorf("reading response: %w", err)
		}

		if resp.StatusCode != http.StatusOK {
			return &httpStatusError{
				StatusCode: resp.StatusCode,
				Body:       truncateBytes(respBody, 500),
				Endpoint:   endpoint,
			}
		}

		return nil
	}, retryOpts); err != nil {
		return "", nil, false, fmt.Errorf("generating content: %w", err)
	}

	var chatResp chatResponse
	if err := json.Unmarshal(respBody, &chatResp); err != nil {
		return "", nil, false, fmt.Errorf("parsing response JSON: %w (raw: %s)", err, truncateBytes(respBody, 500))
	}

	if len(chatResp.Choices) == 0 {
		return "", nil, false, fmt.Errorf("empty response from model (no choices)")
	}

	text := chatResp.Choices[0].Message.Content
	if text == "" {
		return "", nil, false, fmt.Errorf("empty content in model response")
	}

	truncated := chatResp.Choices[0].FinishReason == "length"

	slog.Debug("raw model response", "length", len(text))

	return text, chatResp.Usage.tokenUsage(), truncated, nil
}

// Close is a no-op for the HTTP provider.
func (p *HTTPProvider) Close() {}

func truncateBytes(b []byte, max int) string {
	if len(b) <= max {
		return string(b)
	}
	return string(b[:max]) + "..."
}
