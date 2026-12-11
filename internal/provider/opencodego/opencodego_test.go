package opencodego

import (
	"context"
	"net/http"
	"net/http/httptest"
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
