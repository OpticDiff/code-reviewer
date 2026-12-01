package model

import (
	"context"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"google.golang.org/genai"
)

var candelaSessionIDPattern = regexp.MustCompile(`^[a-zA-Z0-9\-]{1,128}$`)

func TestSanitizeSessionID(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"slashes and underscores", "pr-org/repo_name-42", "pr-org-repo-name-42"},
		{"dots and colons", "mr:invenero.group-542", "mr-invenero-group-542"},
		{"leading trailing garbage", "--foo/bar--", "foo-bar"},
		{"only invalid", "///...", ""},
		{"over 128 chars", strings.Repeat("a", 150), strings.Repeat("a", 128)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := SanitizeSessionID(tc.in)
			if got != tc.want {
				t.Errorf("SanitizeSessionID(%q) = %q, want %q", tc.in, got, tc.want)
			}
			if got != "" && !candelaSessionIDPattern.MatchString(got) {
				t.Errorf("SanitizeSessionID(%q) = %q violates Candela pattern", tc.in, got)
			}
		})
	}
}

func TestNewTraceMetadata_TraceparentEnv(t *testing.T) {
	t.Run("inherits valid TRACEPARENT", func(t *testing.T) {
		t.Setenv("TRACEPARENT", "00-4BF92F3577B34DA6A3CE929D0E0E4736-00f067aa0ba902b7-01")
		meta := NewTraceMetadata("mr-1", "security", true)
		if meta.TraceID != "4bf92f3577b34da6a3ce929d0e0e4736" {
			t.Errorf("TraceID = %q, want inherited lowercase trace ID", meta.TraceID)
		}
		if meta.Environment != "ci" || meta.ServiceName != "code-reviewer" {
			t.Errorf("unexpected metadata: %+v", meta)
		}
	})

	t.Run("ignores invalid or all-zero TRACEPARENT", func(t *testing.T) {
		for _, bad := range []string{"invalid", "00-00000000000000000000000000000000-00f067aa0ba902b7-01"} {
			t.Setenv("TRACEPARENT", bad)
			meta := NewTraceMetadata("local", "", false)
			if len(meta.TraceID) != 32 || meta.TraceID == strings.Repeat("0", 32) {
				t.Errorf("bad TRACEPARENT=%q produced invalid TraceID %q", bad, meta.TraceID)
			}
			if meta.Environment != "local" {
				t.Errorf("Environment = %q, want local", meta.Environment)
			}
		}
	})
}

func TestHTTPProviderAndChatter_TraceHeaders(t *testing.T) {
	t.Setenv("TRACEPARENT", "00-11111111111111111111111111111111-2222222222222222-01")
	meta := NewTraceMetadata("mr-group/proj-99", "security", true)

	var seen []http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Header.Clone())
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"summary\":\"ok\",\"findings\":[]}"}}]}`))
	}))
	defer srv.Close()

	p, err := NewHTTPProvider(srv.URL+"/v1", "secret", "gpt-4o")
	if err != nil {
		t.Fatal(err)
	}
	p.SetTraceMetadata(meta)

	if _, err := p.Review(WithReviewPhase(context.Background(), "chunk"), "sys", "diff"); err != nil {
		t.Fatalf("Review: %v", err)
	}
	chatter := NewHTTPChatter(p)
	if _, err := chatter.Chat(WithReviewPhase(context.Background(), "agent"), []*genai.Content{genai.NewContentFromText("hi", genai.RoleUser)}, nil); err != nil {
		t.Fatalf("Chat: %v", err)
	}

	if len(seen) != 2 {
		t.Fatalf("expected 2 requests, got %d", len(seen))
	}

	wantPhases := []string{"candela.job_id=security.chunk", "candela.job_id=security.agent"}
	for idx, wantBaggage := range wantPhases {
		h := seen[idx]
		if tp := h.Get("Traceparent"); !strings.HasPrefix(tp, "00-11111111111111111111111111111111-") {
			t.Errorf("req[%d] Traceparent = %q", idx, tp)
		}
		if sid := h.Get("X-Session-Id"); sid != "mr-group-proj-99" {
			t.Errorf("req[%d] X-Session-Id = %q, want mr-group-proj-99", idx, sid)
		}
		if h.Get("X-Service-Name") != "code-reviewer" || h.Get("X-Environment") != "ci" {
			t.Errorf("req[%d] service/env = %q/%q", idx, h.Get("X-Service-Name"), h.Get("X-Environment"))
		}
		if h.Get("Baggage") != wantBaggage {
			t.Errorf("req[%d] Baggage = %q, want %q", idx, h.Get("Baggage"), wantBaggage)
		}
	}
}

func TestVertexProvider_TraceHeadersOnlyWhenProxied(t *testing.T) {
	t.Setenv("TRACEPARENT", "00-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa-bbbbbbbbbbbbbbbb-01")
	meta := NewTraceMetadata("local", "", false)

	checkHeaders := func(t *testing.T, proxied bool) http.Header {
		t.Helper()
		var got http.Header
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			got = r.Header.Clone()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"candidates":[{"content":{"role":"model","parts":[{"text":"{\"summary\":\"ok\",\"findings\":[]}"}]}}]}`))
		}))
		defer srv.Close()

		client, err := genai.NewClient(context.Background(), &genai.ClientConfig{
			Backend:     genai.BackendGeminiAPI,
			APIKey:      "k",
			HTTPOptions: genai.HTTPOptions{BaseURL: srv.URL},
		})
		if err != nil {
			t.Fatal(err)
		}
		p := &Provider{client: client, modelName: "gemini-2.5-flash", proxied: proxied}
		p.SetTraceMetadata(meta)
		if _, err := p.Review(WithReviewPhase(context.Background(), "chunk"), "sys", "diff"); err != nil {
			t.Fatalf("Review(proxied=%v): %v", proxied, err)
		}
		return got
	}

	proxiedHdrs := checkHeaders(t, true)
	if !strings.HasPrefix(proxiedHdrs.Get("Traceparent"), "00-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa-") {
		t.Errorf("proxied Traceparent = %q", proxiedHdrs.Get("Traceparent"))
	}
	if proxiedHdrs.Get("Baggage") != "candela.job_id=review.chunk" {
		t.Errorf("proxied Baggage = %q, want candela.job_id=review.chunk", proxiedHdrs.Get("Baggage"))
	}

	directHdrs := checkHeaders(t, false)
	if directHdrs.Get("Traceparent") != "" || directHdrs.Get("X-Session-Id") != "" {
		t.Errorf("direct Vertex call leaked trace headers: Traceparent=%q X-Session-Id=%q",
			directHdrs.Get("Traceparent"), directHdrs.Get("X-Session-Id"))
	}
}

func TestVertexProvider_BlocksRedirectWithTraceHeaders(t *testing.T) {
	destHit := false
	dest := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		destHit = true
		w.WriteHeader(http.StatusOK)
	}))
	defer dest.Close()

	var proxyHeaders http.Header
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxyHeaders = r.Header.Clone()
		http.Redirect(w, r, dest.URL, http.StatusFound)
	}))
	defer proxy.Close()

	// Construct client with default HTTPClient (HTTPClient: nil) and install CheckRedirect
	// on client.ClientConfig().HTTPClient, matching NewProvider's proxied path.
	client, err := genai.NewClient(context.Background(), &genai.ClientConfig{
		Backend:     genai.BackendGeminiAPI,
		APIKey:      "k",
		HTTPOptions: genai.HTTPOptions{BaseURL: proxy.URL},
	})
	if err != nil {
		t.Fatal(err)
	}
	if hc := client.ClientConfig().HTTPClient; hc == nil {
		t.Fatal("expected SDK-initialized HTTPClient")
	} else {
		hc.CheckRedirect = blockModelRedirects
	}

	p := &Provider{client: client, modelName: "gemini-2.5-flash", proxied: true}
	p.SetTraceMetadata(NewTraceMetadata("mr-1", "security", true))

	_, err = p.Review(WithReviewPhase(context.Background(), "chunk"), "sys", "diff")
	if err == nil || !strings.Contains(err.Error(), "redirects are not followed") {
		t.Fatalf("expected redirect block error, got %v", err)
	}
	if proxyHeaders.Get("X-Session-Id") != "mr-1" {
		t.Errorf("proxy X-Session-Id = %q, want mr-1", proxyHeaders.Get("X-Session-Id"))
	}
	if destHit {
		t.Error("redirect target must never be contacted with trace headers")
	}
}
