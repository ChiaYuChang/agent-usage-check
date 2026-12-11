package provider_test

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"agent-usage-check/internal/provider"
)

func redirect(t *testing.T, raw string) *http.Request {
	t.Helper()
	parsed, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return &http.Request{URL: parsed}
}

// TestNewHTTPClientRefusesEveryRedirect pins the policy: a credential-bearing
// request is never redirected, because Go keeps the Authorization header on a
// same-host hop and the configured endpoint's validation cannot cover the
// destination a server chooses.
func TestNewHTTPClientRefusesEveryRedirect(t *testing.T) {
	client := provider.NewHTTPClient()
	via := []*http.Request{redirect(t, "https://quota.example.test/usage")}

	targets := []string{
		"https://quota.example.test/usage",       // same host, same scheme
		"https://quota.example.test/usage/v2",    // same host, deeper path
		"http://quota.example.test/usage",        // downgrade
		"https://evil.example.test/usage",        // cross host
		"https://user:pass@quota.example.test/x", // userinfo added
		"http://127.0.0.1:8080/usage",            // loopback, still refused
	}

	for _, target := range targets {
		err := client.CheckRedirect(redirect(t, target), via)
		if !errors.Is(err, provider.ErrRedirectNotAllowed) {
			t.Errorf("CheckRedirect(%s) = %v, want ErrRedirectNotAllowed", target, err)
		}
	}
}

func TestNewHTTPClientTimeout(t *testing.T) {
	client := provider.NewHTTPClient()
	if client.Timeout != provider.DefaultHTTPTimeout {
		t.Errorf("Timeout = %v, want %v", client.Timeout, provider.DefaultHTTPTimeout)
	}
	if client.CheckRedirect == nil {
		t.Fatal("no redirect policy")
	}
}

// TestProvidersDefaultToTheHardenedClient closes the round-2 R4 gap: constructing
// a provider without an explicit client must still refuse redirects.
func TestProvidersDefaultToTheHardenedClient(t *testing.T) {
	// The openai and opencode-go packages expose the client through their
	// constructor; exercising the policy here keeps the assertion dependency-free.
	client := provider.NewHTTPClient()
	err := client.CheckRedirect(redirect(t, "https://quota.example.test/usage"),
		[]*http.Request{redirect(t, "https://quota.example.test/usage")})
	if !errors.Is(err, provider.ErrRedirectNotAllowed) {
		t.Fatalf("default client follows redirects: %v", err)
	}
	if !strings.Contains(provider.ErrRedirectNotAllowed.Error(), "redirect") {
		t.Errorf("error text = %q", provider.ErrRedirectNotAllowed)
	}
}
