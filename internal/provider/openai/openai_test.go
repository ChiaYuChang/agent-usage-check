package openai

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agent-usage-check/internal/provider"
)

func TestOpenAIFetchUsage(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/usage", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{
			"rate_limit": {
				"primary_window": { "remaining_percent": 85, "reset_after_seconds": 3600 },
				"secondary_window": { "used_percent": 40, "reset_after_seconds": 72000 }
			}
		}`))
	})
	mux.HandleFunc("/credits", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{
			"credits": [
				{ "status": "available", "expires_at": "2026-08-30T00:00:00Z" }
			]
		}`))
	})

	server := httptest.NewServer(mux)
	defer server.Close()

	tempDir := t.TempDir()
	authFile := filepath.Join(tempDir, "auth.json")
	if err := os.WriteFile(authFile, []byte(`{"tokens":{"access_token":"test-token"}}`), 0600); err != nil {
		t.Fatalf("failed to write auth file: %v", err)
	}

	token, err := provider.TokenOrJSON([]byte(`{"tokens":{"access_token":"test-token"}}`), ParseToken)
	if err != nil {
		t.Fatal(err)
	}
	p, err := New(Options{Token: token, HTTP: server.Client()})
	if err != nil {
		t.Fatal(err)
	}
	p.usageEndpoint = server.URL + "/usage"
	p.creditsEndpoint = server.URL + "/credits"

	st, err := p.FetchUsage(context.Background())
	if err != nil {
		t.Fatalf("FetchUsage failed: %v", err)
	}

	if st.Provider != "openai" {
		t.Errorf("Provider = %q, want openai", st.Provider)
	}

	rem5h, ok := provider.Percentage(st.Primary)
	if !ok || rem5h != 85 {
		t.Errorf("Primary = (%d, %t), want (85, true)", rem5h, ok)
	}

	rem1w, ok := provider.Percentage(st.Secondary)
	if !ok || rem1w != 60 { // used_percent 40 -> remaining 60
		t.Errorf("Secondary = (%d, %t), want (60, true)", rem1w, ok)
	}

	if len(st.Credits) != 0 {
		t.Errorf("FetchUsage must not fetch credits, got %+v", st.Credits)
	}
}

// TestFetchUsageRequestsOnlyUsage is the R1 regression: the status contract says
// one run performs one upstream call, and a credits failure must never discard
// quota data that already arrived.
func TestFetchUsageRequestsOnlyUsage(t *testing.T) {
	var usageCalls, creditCalls int
	mux := http.NewServeMux()
	mux.HandleFunc("/usage", func(w http.ResponseWriter, r *http.Request) {
		usageCalls++
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"rate_limit":{"primary_window":{"remaining_percent":85}}}`))
	})
	mux.HandleFunc("/credits", func(w http.ResponseWriter, r *http.Request) {
		creditCalls++
		http.Error(w, "denied", http.StatusForbidden)
	})

	server := httptest.NewServer(mux)
	defer server.Close()

	p := newTestProvider(t, server, "test-token")

	st, err := p.FetchUsage(context.Background())
	if err != nil {
		t.Fatalf("FetchUsage failed: %v", err)
	}
	if usageCalls != 1 {
		t.Errorf("usage calls = %d, want 1", usageCalls)
	}
	if creditCalls != 0 {
		t.Errorf("credits calls = %d, want 0: a status fetch must not touch a second endpoint", creditCalls)
	}
	if got, ok := provider.Percentage(st.Primary); !ok || got != 85 {
		t.Errorf("Primary = (%d, %t), want (85, true)", got, ok)
	}
}

func TestFetchCreditsIsSeparateAndOptional(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/usage", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"rate_limit":{"primary_window":{"remaining_percent":85}}}`))
	})
	mux.HandleFunc("/credits", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"credits":[{"status":"available","expires_at":"2026-08-30T00:00:00Z"}]}`))
	})

	server := httptest.NewServer(mux)
	defer server.Close()

	p := newTestProvider(t, server, "test-token")

	credits, err := p.FetchCredits(context.Background())
	if err != nil {
		t.Fatalf("FetchCredits failed: %v", err)
	}
	if len(credits) != 1 || credits[0].Status != "available" {
		t.Errorf("credits = %+v", credits)
	}

	// A failing credits endpoint must not affect the quota fetch.
	server.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/credits" {
			http.Error(w, "denied", http.StatusForbidden)
			return
		}
		w.Write([]byte(`{"rate_limit":{"primary_window":{"remaining_percent":85}}}`))
	})
	if _, err := p.FetchCredits(context.Background()); provider.StatusFrom(err).Code != provider.StatusForbidden {
		t.Errorf("FetchCredits error = %v, want FORBIDDEN", err)
	}
	if _, err := p.FetchUsage(context.Background()); err != nil {
		t.Errorf("FetchUsage broke after a credits failure: %v", err)
	}
}

func newTestProvider(t *testing.T, server *httptest.Server, raw string) *Provider {
	t.Helper()
	token, err := provider.TokenOrJSON([]byte(raw), ParseToken)
	if err != nil {
		t.Fatal(err)
	}
	p, err := New(Options{Token: token, HTTP: server.Client()})
	if err != nil {
		t.Fatal(err)
	}
	p.usageEndpoint = server.URL + "/usage"
	p.creditsEndpoint = server.URL + "/credits"
	return p
}

// TestFetchUsageClassifiesFailures is the round-2 T1 gap: the OpenAI transport and
// parse classifications had no test, so reverting them stayed green.
func TestFetchUsageClassifiesFailures(t *testing.T) {
	t.Run("transport", func(t *testing.T) {
		p := newTestProvider(t, newClosedServer(t), "test-token")
		_, err := p.FetchUsage(t.Context())
		if got := provider.StatusFrom(err).Code; got != provider.StatusNetworkError {
			t.Errorf("transport failure = %q, want NETWORK_ERROR (%v)", got, err)
		}
	})

	t.Run("parse", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Write([]byte("not json"))
		}))
		defer server.Close()

		p := newTestProvider(t, server, "test-token")
		_, err := p.FetchUsage(t.Context())
		if got := provider.StatusFrom(err).Code; got != provider.StatusParseFailed {
			t.Errorf("parse failure = %q, want PARSE_FAILED (%v)", got, err)
		}
	})

	t.Run("credentials endpoint failure keeps usage", func(t *testing.T) {
		mux := http.NewServeMux()
		mux.HandleFunc("/usage", func(w http.ResponseWriter, r *http.Request) {
			w.Write([]byte(`{"rate_limit":{"primary_window":{"remaining_percent":85}}}`))
		})
		mux.HandleFunc("/credits", func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "denied", http.StatusForbidden)
		})
		server := httptest.NewServer(mux)
		defer server.Close()

		p := newTestProvider(t, server, "test-token")
		if _, err := p.FetchUsage(t.Context()); err != nil {
			t.Errorf("credits failure must not affect the usage fetch: %v", err)
		}
	})
}

// newClosedServer returns a server whose URL no longer accepts connections.
func newClosedServer(t *testing.T) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	server.Close()
	return server
}

// TestDefaultClientRefusesRedirect covers the round-4 gap: Options.HTTP nil must
// still refuse a redirect, and nothing exercised that fallback.
func TestDefaultClientRefusesRedirect(t *testing.T) {
	var redirected int
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		redirected++
		w.Write([]byte(`{"rate_limit":{"primary_window":{"remaining_percent":10}}}`))
	}))
	defer target.Close()

	var origin int
	origin_ := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin++
		http.Redirect(w, r, target.URL+r.URL.Path, http.StatusFound)
	}))
	defer origin_.Close()

	token, err := provider.TokenOrJSON([]byte("test-token"), ParseToken)
	if err != nil {
		t.Fatal(err)
	}
	p, err := New(Options{Token: token}) // HTTP nil on purpose: use the default client.
	if err != nil {
		t.Fatal(err)
	}
	p.usageEndpoint = origin_.URL + "/usage"

	if _, err := p.FetchUsage(t.Context()); provider.StatusFrom(err).Code != provider.StatusNetworkError {
		t.Fatalf("FetchUsage() = %v, want NETWORK_ERROR", err)
	}
	if origin != 1 {
		t.Errorf("origin saw %d requests, want 1", origin)
	}
	if redirected != 0 {
		t.Errorf("the default client followed a redirect (%d requests reached the target)", redirected)
	}
}

// TestCredentialFormsAccepted pins what providers.openai.auth and
// $OPENAI_ACCESS_TOKEN may contain. A JSON document is one option, not the only
// one: a bare access token works, which is what a token handed out by tooling or
// held in a secret store usually is.
func TestCredentialFormsAccepted(t *testing.T) {
	accepted := map[string]string{
		"bare token":            "eyJhbGciOiJSUzI1NiJ9.bare-access-token",
		"padded bare token":     "  eyJhbGciOiJSUzI1NiJ9.bare-access-token  ",
		"quoted token":          `"eyJhbGciOiJSUzI1NiJ9.quoted-token"`,
		"auth.json document":    `{"tokens":{"access_token":"from-json","refresh_token":"ignored"}}`,
		"multiline auth.json":   "{\n  \"tokens\": {\n    \"access_token\": \"from-multiline\"\n  }\n}\n",
		"BOM-prefixed document": "\xef\xbb\xbf{\"tokens\":{\"access_token\":\"from-bom\"}}",
	}

	for name, raw := range accepted {
		token, err := provider.TokenOrJSON([]byte(raw), ParseToken)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		switch name {
		case "auth.json document":
			if token.Raw() != "from-json" {
				t.Errorf("%s: token = %q", name, token.Raw())
			}
		case "multiline auth.json":
			if token.Raw() != "from-multiline" {
				t.Errorf("%s: token = %q", name, token.Raw())
			}
		case "BOM-prefixed document":
			if token.Raw() != "from-bom" {
				t.Errorf("%s: token = %q", name, token.Raw())
			}
		default:
			if token.Raw() != "eyJhbGciOiJSUzI1NiJ9.bare-access-token" && token.Raw() != "eyJhbGciOiJSUzI1NiJ9.quoted-token" {
				t.Errorf("%s: token = %q", name, token.Raw())
			}
		}
	}

	rejected := map[string]string{
		"document without a token": `{"unexpected":"value"}`,
		"refresh token only":       `{"tokens":{"refresh_token":"secret"}}`,
		"truncated document":       `{"tokens":{"access_token":"x"`,
	}
	for name, raw := range rejected {
		if token, err := provider.TokenOrJSON([]byte(raw), ParseToken); err == nil {
			t.Errorf("%s: accepted as a token: %q", name, token.Raw())
		}
	}
}

// TestBareTokenIsSentAsBearer proves the accepted form reaches the wire unchanged.
func TestBareTokenIsSentAsBearer(t *testing.T) {
	const bare = "eyJhbGciOiJSUzI1NiJ9.bare-access-token"

	var got string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"rate_limit":{"primary_window":{"remaining_percent":42}}}`))
	}))
	defer server.Close()

	token, err := provider.TokenOrJSON([]byte(bare), ParseToken)
	if err != nil {
		t.Fatal(err)
	}
	p, err := New(Options{Token: token, HTTP: server.Client()})
	if err != nil {
		t.Fatal(err)
	}
	p.usageEndpoint = server.URL + "/usage"

	if _, err := p.FetchUsage(t.Context()); err != nil {
		t.Fatalf("FetchUsage: %v", err)
	}
	if got != "Bearer "+bare {
		t.Errorf("Authorization = %q, want Bearer %s", got, bare)
	}
}

// TestAPIKeyRejected pins the credential class. The usage endpoint is ChatGPT's
// backend: it needs the Codex OAuth access token and rejects API keys, so an sk-
// value must fail locally with an actionable message instead of a bare 401.
func TestAPIKeyRejected(t *testing.T) {
	for _, key := range []string{"sk-proj-abc123", "sk-", "sk-anything"} {
		token, err := provider.TokenOrJSON([]byte(key), ParseToken)
		if err != nil {
			t.Fatalf("TokenOrJSON(%q) = %v", key, err)
		}
		if _, err := New(Options{Token: token}); err == nil {
			t.Errorf("New() accepted an API key %q", key)
		} else if !strings.Contains(err.Error(), "tokens.access_token") {
			t.Errorf("error = %v, want it to name the expected credential", err)
		}
	}

	// A Codex access token is a JWT, so it must not be caught by the guard.
	for _, token := range []string{"eyJhbGciOiJSUzI1NiJ9.payload.sig", "opaque-token"} {
		parsed, err := provider.TokenOrJSON([]byte(token), ParseToken)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := New(Options{Token: parsed}); err != nil {
			t.Errorf("New() rejected %q: %v", token, err)
		}
	}
}

// TestFetchUsageConvertsRelativeReset keeps the JSON reset projection fed: the
// upstream reports reset_after_seconds, and only a converted ResetTime reaches it.
func TestFetchUsageConvertsRelativeReset(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/usage", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"rate_limit":{"primary_window":{"remaining_percent":85,"reset_after_seconds":3600}}}`))
	})
	server := httptest.NewServer(mux)
	defer server.Close()

	p := newTestProvider(t, server, "test-token")
	before := time.Now()

	st, err := p.FetchUsage(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if st.Primary == nil || st.Primary.ResetTime == nil {
		t.Fatalf("no absolute reset time: %+v", st.Primary)
	}
	delta := st.Primary.ResetTime.Sub(before)
	if delta < 59*time.Minute || delta > 62*time.Minute {
		t.Errorf("ResetTime is %s away, want about an hour", delta)
	}
}
