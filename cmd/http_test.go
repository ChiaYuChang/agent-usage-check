package main

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func redirectRequest(t *testing.T, raw string) *http.Request {
	t.Helper()
	parsed, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return &http.Request{URL: parsed}
}

// TestHTTPClientRefusesDowngradeRedirect is the R4 regression: the configured
// endpoint is validated, but a server-chosen redirect is not, and Go keeps the
// Authorization header on a same-host redirect.
func TestHTTPClientRefusesDowngradeRedirect(t *testing.T) {
	client := newHTTPClient()
	via := []*http.Request{redirectRequest(t, "https://quota.example.test/usage")}

	err := client.CheckRedirect(redirectRequest(t, "http://quota.example.test/usage"), via)
	if err == nil {
		t.Fatal("https -> http redirect accepted, the bearer token would travel in cleartext")
	}
	if !strings.Contains(err.Error(), "http") {
		t.Errorf("error = %v", err)
	}
}

func TestHTTPClientRefusesCrossHostRedirect(t *testing.T) {
	client := newHTTPClient()
	via := []*http.Request{redirectRequest(t, "https://quota.example.test/usage")}

	if err := client.CheckRedirect(redirectRequest(t, "https://evil.example.test/usage"), via); err == nil {
		t.Fatal("cross-host redirect accepted")
	}
}

func TestHTTPClientRefusesRedirectAddingCredentials(t *testing.T) {
	client := newHTTPClient()
	via := []*http.Request{redirectRequest(t, "https://quota.example.test/usage")}

	if err := client.CheckRedirect(redirectRequest(t, "https://user:pass@quota.example.test/usage"), via); err == nil {
		t.Fatal("redirect adding userinfo accepted")
	}
}

func TestHTTPClientAllowsSafeRedirects(t *testing.T) {
	client := newHTTPClient()
	via := []*http.Request{redirectRequest(t, "https://quota.example.test/usage")}

	for _, target := range []string{
		"https://quota.example.test/usage/v2",
		"https://quota.example.test/other",
	} {
		if err := client.CheckRedirect(redirectRequest(t, target), via); err != nil {
			t.Errorf("safe redirect %q rejected: %v", target, err)
		}
	}

	loopbackVia := []*http.Request{redirectRequest(t, "http://127.0.0.1:8080/usage")}
	if err := client.CheckRedirect(redirectRequest(t, "http://127.0.0.1:8080/usage2"), loopbackVia); err != nil {
		t.Errorf("loopback http redirect rejected: %v", err)
	}
}

func TestHTTPClientStopsAfterFiveRedirects(t *testing.T) {
	client := newHTTPClient()
	via := make([]*http.Request, 5)
	for i := range via {
		via[i] = redirectRequest(t, "https://quota.example.test/usage")
	}
	if err := client.CheckRedirect(redirectRequest(t, "https://quota.example.test/usage"), via); err == nil {
		t.Fatal("redirect loop not stopped")
	}
}
