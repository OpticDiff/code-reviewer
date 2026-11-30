package model

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/http"
	"os"
	"strings"
)

type reviewPhaseKey struct{}

// WithReviewPhase attaches a review execution phase (e.g. "intent", "chunk",
// "agent", "summary", "explain") to ctx for downstream trace/job attribution.
func WithReviewPhase(ctx context.Context, phase string) context.Context {
	if phase == "" {
		return ctx
	}
	return context.WithValue(ctx, reviewPhaseKey{}, phase)
}

// ReviewPhaseFromContext returns the active review execution phase from ctx, or "".
func ReviewPhaseFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	if v, ok := ctx.Value(reviewPhaseKey{}).(string); ok {
		return v
	}
	return ""
}

// TraceMetadata holds Candela trace, session, service, environment, and job-attribution
// metadata emitted as HTTP headers on outbound model API requests.
type TraceMetadata struct {
	TraceID     string
	SessionID   string
	ServiceName string
	Environment string
	Profile     string
}

// NewTraceMetadata creates a TraceMetadata instance for a single CLI invocation.
// If TRACEPARENT is set in the environment and valid, its 32-hex trace ID is
// inherited so code-reviewer spans nest under the caller's trace.
func NewTraceMetadata(sessionRaw, profile string, isCI bool) *TraceMetadata {
	traceID := parseW3CTraceID(os.Getenv("TRACEPARENT"))
	if traceID == "" {
		traceID = randomHexID(16)
	}
	env := "local"
	if isCI {
		env = "ci"
	}
	return &TraceMetadata{
		TraceID:     traceID,
		SessionID:   SanitizeSessionID(sessionRaw),
		ServiceName: "code-reviewer",
		Environment: env,
		Profile:     profile,
	}
}

// Headers builds fresh W3C Trace Context and Candela attribution headers for an
// outbound HTTP request, incorporating any active phase from ctx.
func (m *TraceMetadata) Headers(ctx context.Context) http.Header {
	if m == nil || m.TraceID == "" {
		return nil
	}
	h := make(http.Header)
	spanID := randomHexID(8)
	h.Set("Traceparent", fmt.Sprintf("00-%s-%s-01", m.TraceID, spanID))
	if m.SessionID != "" {
		h.Set("X-Session-Id", m.SessionID)
	}
	if m.ServiceName != "" {
		h.Set("X-Service-Name", m.ServiceName)
	}
	if m.Environment != "" {
		h.Set("X-Environment", m.Environment)
	}

	jobBase := m.Profile
	if jobBase == "" {
		jobBase = "review"
	}
	if phase := ReviewPhaseFromContext(ctx); phase != "" {
		jobBase = jobBase + "." + phase
	}
	if jobID := SanitizeJobID(jobBase); jobID != "" {
		h.Set("Baggage", "candela.job_id="+jobID)
	}
	return h
}

// MergeHTTPHeaders copies non-auth, non-content-type headers from src into dst.
func MergeHTTPHeaders(dst, src http.Header) {
	if dst == nil || len(src) == 0 {
		return
	}
	for k, vals := range src {
		if strings.EqualFold(k, "Authorization") || strings.EqualFold(k, "Content-Type") {
			continue
		}
		if len(vals) > 0 {
			dst.Set(k, vals[0])
		}
	}
}

// SanitizeSessionID normalizes raw into Candela's X-Session-Id pattern (`^[a-zA-Z0-9\-]{1,128}$`).
func SanitizeSessionID(raw string) string {
	return sanitizePattern(raw, func(r rune) bool {
		return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-'
	})
}

// SanitizeJobID normalizes raw into Candela's candela.job_id pattern (`^[a-zA-Z0-9\-._]{1,128}$`).
func SanitizeJobID(raw string) string {
	return sanitizePattern(raw, func(r rune) bool {
		return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '.' || r == '_'
	})
}

func sanitizePattern(raw string, allowed func(rune) bool) string {
	var b strings.Builder
	b.Grow(min(len(raw), 128))
	lastHyphen := false
	for _, r := range raw {
		if allowed(r) {
			if r == '-' {
				if lastHyphen || b.Len() == 0 {
					continue
				}
				lastHyphen = true
			} else {
				lastHyphen = false
			}
			b.WriteRune(r)
		} else {
			if !lastHyphen && b.Len() > 0 {
				b.WriteByte('-')
				lastHyphen = true
			}
		}
		if b.Len() >= 128 {
			break
		}
	}
	return strings.Trim(b.String(), "-")
}

func parseW3CTraceID(tp string) string {
	parts := strings.Split(strings.TrimSpace(tp), "-")
	if len(parts) != 4 || parts[0] != "00" {
		return ""
	}
	if !isNonZeroHex(parts[1], 32) || !isNonZeroHex(parts[2], 16) || !isHexString(parts[3], 2) {
		return ""
	}
	return strings.ToLower(parts[1])
}

func isNonZeroHex(s string, wantLen int) bool {
	if !isHexString(s, wantLen) {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] != '0' {
			return true
		}
	}
	return false
}

func isHexString(s string, wantLen int) bool {
	if len(s) != wantLen {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		isHex := (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
		if !isHex {
			return false
		}
	}
	return true
}

func randomHexID(numBytes int) string {
	buf := make([]byte, numBytes)
	for {
		_, _ = rand.Read(buf)
		nonZero := false
		for _, b := range buf {
			if b != 0 {
				nonZero = true
				break
			}
		}
		if nonZero {
			return hex.EncodeToString(buf)
		}
	}
}
