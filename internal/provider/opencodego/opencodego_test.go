package opencodego

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"agent-usage-check/internal/provider"
)

const sampleUsageJSON = `{
  "usage": {
    "rolling": { "status": "ok", "percent": 12, "resetsAt": "2026-09-10T12:00:00Z" },
    "weekly": { "status": "ok", "percent": 78, "resetsAt": "2026-09-14T00:00:00Z" },
    "monthly": { "status": "ok", "percent": 94, "resetsAt": "2026-10-01T00:00:00Z" }
  }
}`

func testServer(t *testing.T, body string, status int, wantKey string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer "+wantKey {
			t.Errorf("Authorization = %q, want %q", got, "Bearer "+wantKey)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		w.Write([]byte(body))
	}))
}

func TestFetchUsage(t *testing.T) {
	server := testServer(t, sampleUsageJSON, http.StatusOK, "test-key")
	defer server.Close()

	p, err := New(Options{Token: "test-key", Endpoint: server.URL, HTTP: server.Client()})
	if err != nil {
		t.Fatal(err)
	}

	st, err := p.FetchUsage(context.Background())
	if err != nil {
		t.Fatalf("FetchUsage failed: %v", err)
	}

	if st.Provider != "opencode-go" {
		t.Errorf("Provider = %q, want opencode-go", st.Provider)
	}

	// percent is *used*, so remaining = 100 - percent
	rem5h, ok := provider.Percentage(st.Primary)
	if !ok || rem5h != 88 {
		t.Errorf("Primary 5h remaining = (%d, %t), want (88, true)", rem5h, ok)
	}
	rem1w, ok := provider.Percentage(st.Secondary)
	if !ok || rem1w != 22 {
		t.Errorf("Secondary 1w remaining = (%d, %t), want (22, true)", rem1w, ok)
	}

	if len(st.Groups) != 1 {
		t.Fatalf("len(Groups) = %d, want 1", len(st.Groups))
	}
	monthly, ok := st.Groups[0].Windows["monthly"]
	if ok && !monthly.Calendar {
		t.Error("the monthly window must be marked as a billing period")
	}
	// Only the monthly window follows a billing date; the rolling and weekly windows
	// are the same mechanism, both counting from first use.
	for _, key := range []string{"rolling", "weekly"} {
		if window, ok := st.Groups[0].Windows[key]; ok && window.Calendar {
			t.Errorf("%s must not be marked as a billing period", key)
		}
	}
	if !ok {
		t.Fatalf("Groups[0].Windows missing monthly: %v", st.Groups[0].Windows)
	}
	remMonthly, ok := provider.Percentage(monthly)
	if !ok || remMonthly != 6 {
		t.Errorf("monthly remaining = (%d, %t), want (6, true)", remMonthly, ok)
	}

	if st.Primary.ResetTime == nil || st.Primary.ResetAfter == nil {
		t.Errorf("Primary missing reset info: %+v", st.Primary)
	}
}

func TestFetchUsageUnauthorized(t *testing.T) {
	server := testServer(t, `{"type":"error"}`, http.StatusUnauthorized, "bad-key")
	defer server.Close()

	p, err := New(Options{Token: "bad-key", Endpoint: server.URL, HTTP: server.Client()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.FetchUsage(context.Background()); err == nil {
		t.Fatal("expected error for 401, got nil")
	}
}

func TestFetchUsageNoSubscription(t *testing.T) {
	server := testServer(t, `{"type":"error"}`, http.StatusForbidden, "test-key")
	defer server.Close()

	p, err := New(Options{Token: "test-key", Endpoint: server.URL, HTTP: server.Client()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.FetchUsage(context.Background()); err == nil {
		t.Fatal("expected error for 403, got nil")
	}
}

func TestFetchUsageClassifiesFailures(t *testing.T) {
	// Parse failure
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("not json"))
	}))
	defer server.Close()

	p, err := New(Options{Token: "k", Endpoint: server.URL, HTTP: server.Client()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.FetchUsage(t.Context()); provider.StatusFrom(err).Code != provider.StatusParseFailed {
		t.Errorf("parse failure = %v, want PARSE_FAILED", err)
	}

	// Transport failure
	dead := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	deadURL := dead.URL
	dead.Close()
	p, err = New(Options{Token: "k", Endpoint: deadURL, HTTP: &http.Client{}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.FetchUsage(t.Context()); provider.StatusFrom(err).Code != provider.StatusNetworkError {
		t.Errorf("transport failure = %v, want NETWORK_ERROR", err)
	}

	// HTTP failure carries the typed status
	unauthorised := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		w.Write([]byte(`{"error":{"type":"authentication_error","message":"key expired"}}`))
	}))
	defer unauthorised.Close()
	p, err = New(Options{Token: "k", Endpoint: unauthorised.URL, HTTP: unauthorised.Client()})
	if err != nil {
		t.Fatal(err)
	}
	_, err = p.FetchUsage(t.Context())
	if status := provider.StatusFrom(err); status.Code != provider.StatusUnauthorized || !strings.Contains(status.Details, "key expired") {
		t.Errorf("401 = %+v, want UNAUTHORIZED with the upstream hint", status)
	}
}

// TestDefaultClientRefusesRedirect covers the round-4 gap: Options.HTTP nil must
// still refuse a redirect, and nothing exercised that fallback.
func TestDefaultClientRefusesRedirect(t *testing.T) {
	var redirected int
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		redirected++
		w.Write([]byte(`{"usage":{"rolling":{"percent":10}}}`))
	}))
	defer target.Close()

	var origin int
	origin_ := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin++
		http.Redirect(w, r, target.URL+r.URL.Path, http.StatusFound)
	}))
	defer origin_.Close()

	p, err := New(Options{Token: "test-key", Endpoint: origin_.URL + "/usage"}) // HTTP nil on purpose.
	if err != nil {
		t.Fatal(err)
	}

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
