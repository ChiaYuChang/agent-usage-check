package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agent-usage-check/internal/config"
	"agent-usage-check/internal/formatter"
	"agent-usage-check/internal/provider"
	"agent-usage-check/internal/provider/openai"
	"agent-usage-check/internal/secret"
)

func writeConfigFile(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestRunEmitsConfigErrorOnStdout is the R2 regression: a credential problem
// happens before FetchUsage, yet the output contract promises machine-readable
// output on stdout for a known format.
func TestRunEmitsConfigErrorOnStdout(t *testing.T) {
	t.Setenv("OPENCODE_API_KEY", "")
	path := writeConfigFile(t, "format: json\nproviders:\n  opencode-go: {}\n")

	var stdout, stderr bytes.Buffer
	err := run(t.Context(), options{configPath: path}, &stdout, &stderr)
	if !errors.Is(err, formatter.ErrReported) {
		t.Fatalf("run() = %v, want ErrReported", err)
	}

	var document map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &document); err != nil {
		t.Fatalf("stdout is not valid JSON: %v (%q)", err, stdout.String())
	}
	if document["provider"] != "opencode-go" {
		t.Errorf("provider = %v, want the provider that failed", document["provider"])
	}
	status, ok := document["status"].(map[string]any)
	if !ok {
		t.Fatalf("status missing: %s", stdout.String())
	}
	if status["code"] != "CONFIG_ERROR" {
		t.Errorf("status.code = %v, want CONFIG_ERROR", status["code"])
	}
	if !strings.Contains(stderr.String(), "CONFIG_ERROR") {
		t.Errorf("stderr = %q", stderr.String())
	}

	// The reason must be reported exactly once.
	if got := strings.Count(stderr.String(), "CONFIG_ERROR"); got != 1 {
		t.Errorf("stderr mentions CONFIG_ERROR %d times: %q", got, stderr.String())
	}
}

func TestRunEmitsConfigErrorForUnreadableAuthFile(t *testing.T) {
	path := writeConfigFile(t, `
format: simple
providers:
  opencode-go:
    auth: file:///nonexistent/credential
`)

	var stdout, stderr bytes.Buffer
	if err := run(t.Context(), options{configPath: path}, &stdout, &stderr); !errors.Is(err, formatter.ErrReported) {
		t.Fatalf("run() = %v, want ErrReported", err)
	}

	var document map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &document); err != nil {
		t.Fatalf("stdout is not valid JSON: %v (%q)", err, stdout.String())
	}
	if document["alt"] != "error" {
		t.Errorf("simple alt = %v, want error", document["alt"])
	}
}

// TestRunConfigParseFailureHasNoStdout documents the deliberate exception: an
// unparsable configuration cannot know which format was requested.
func TestRunConfigParseFailureHasNoStdout(t *testing.T) {
	path := writeConfigFile(t, "dispay: nope\n")

	var stdout, stderr bytes.Buffer
	err := run(t.Context(), options{configPath: path}, &stdout, &stderr)
	if err == nil {
		t.Fatal("invalid config accepted")
	}
	if errors.Is(err, formatter.ErrReported) {
		t.Errorf("parse failures must not be pre-reported: %v", err)
	}
	if stdout.Len() != 0 {
		t.Errorf("stdout = %q, want empty", stdout.String())
	}
	if stderr.Len() != 0 {
		t.Errorf("run must not print a parse diagnostic; the caller owns it: %q", stderr.String())
	}
}

func TestResolveConfigPathRejectsRelative(t *testing.T) {
	if _, err := resolveConfigPath("rel/config.yaml"); err == nil {
		t.Fatal("relative --config accepted")
	}
}

func TestParseFlagsDefaultsAreZero(t *testing.T) {
	opts, err := parseFlags(nil)
	if err != nil {
		t.Fatal(err)
	}
	// The whole flag-override scheme depends on this invariant.
	if opts.configPath != "" || opts.provider != "" || opts.format != "" || opts.version {
		t.Errorf("flag defaults are not zero: %+v", opts)
	}
}

// TestRunUnreadableCredentialIsConfigError keeps a filesystem problem out of the
// INTERNAL bucket: an unreadable credential file is a configuration issue.
func TestRunUnreadableCredentialIsConfigError(t *testing.T) {
	path := writeConfigFile(t, `
format: json
providers:
  opencode-go:
    auth: file:///nonexistent/credential
`)

	var stdout, stderr bytes.Buffer
	if err := run(t.Context(), options{configPath: path}, &stdout, &stderr); !errors.Is(err, formatter.ErrReported) {
		t.Fatalf("run() = %v", err)
	}

	var document map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &document); err != nil {
		t.Fatalf("stdout is not valid JSON: %v (%q)", err, stdout.String())
	}
	status, ok := document["status"].(map[string]any)
	if !ok {
		t.Fatalf("status missing: %s", stdout.String())
	}
	if status["code"] != "CONFIG_ERROR" {
		t.Errorf("status.code = %v, want CONFIG_ERROR: an unreadable file is not an internal bug", status["code"])
	}
}

// TestRunRefusesCrossHostRedirect is the round-2 T3 gap: the redirect tests
// exercised the callback directly, so replacing the production client inside run
// stayed green. Two loopback servers make the difference observable.
func TestRunRefusesCrossHostRedirect(t *testing.T) {
	var redirected int
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		redirected++
		w.Write([]byte(`{"usage":{"rolling":{"percent":1}}}`))
	}))
	defer target.Close()

	var initial int
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		initial++
		http.Redirect(w, r, target.URL+r.URL.Path, http.StatusFound)
	}))
	defer origin.Close()

	path := writeConfigFile(t, "format: json\nproviders:\n  opencode-go:\n    auth: text://fake-token\n    endpoint: "+origin.URL+"/usage\n")

	var stdout, stderr bytes.Buffer
	err := run(t.Context(), options{configPath: path}, &stdout, &stderr)
	if !errors.Is(err, formatter.ErrReported) {
		t.Fatalf("run() = %v, want ErrReported", err)
	}
	if initial != 1 {
		t.Errorf("origin saw %d requests, want 1", initial)
	}
	if redirected != 0 {
		t.Errorf("the redirect was followed (%d requests reached the other host)", redirected)
	}

	var document map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &document); err != nil {
		t.Fatalf("stdout is not valid JSON: %v (%q)", err, stdout.String())
	}
	status, ok := document["status"].(map[string]any)
	if !ok || status["code"] != "NETWORK_ERROR" {
		t.Errorf("status = %v, want NETWORK_ERROR", document["status"])
	}
	if strings.Contains(stdout.String(), "fake-token") || strings.Contains(stderr.String(), "fake-token") {
		t.Error("output leaked the credential")
	}
}

// fakeReporter is a provider that also reports credits.
type fakeReporter struct {
	credits    []provider.Credit
	creditsErr error
	calls      int
}

func (f *fakeReporter) Name() string { return "fake" }

func (f *fakeReporter) FetchUsage(context.Context) (*provider.UsageStatus, error) {
	return &provider.UsageStatus{Provider: "fake"}, nil
}

func (f *fakeReporter) FetchCredits(context.Context) ([]provider.Credit, error) {
	f.calls++
	if f.creditsErr != nil {
		return nil, f.creditsErr
	}
	return f.credits, nil
}

// detailsOnly does not implement CreditReporter.
type detailsOnly struct{}

func (detailsOnly) Name() string { return "plain" }

func (detailsOnly) FetchUsage(context.Context) (*provider.UsageStatus, error) {
	return &provider.UsageStatus{Provider: "plain"}, nil
}

// TestAttachCreditsFetches is the T4 guard: the branch that makes the second
// request lives in attachCredits, so disabling it there fails this test.
func TestAttachCreditsFetches(t *testing.T) {
	reporter := &fakeReporter{credits: []provider.Credit{{Status: "available"}}}
	usage := &provider.UsageStatus{Provider: "fake"}

	attachCredits(t.Context(), reporter, usage)

	if reporter.calls != 1 {
		t.Errorf("FetchCredits called %d times, want 1", reporter.calls)
	}
	if len(usage.Credits) != 1 {
		t.Errorf("credits = %+v", usage.Credits)
	}
}

func TestAttachCreditsSurvivesFailure(t *testing.T) {
	reporter := &fakeReporter{creditsErr: errors.New("boom")}
	usage := &provider.UsageStatus{Provider: "fake"}

	attachCredits(t.Context(), reporter, usage)

	if usage.Credits != nil {
		t.Error("a failed fetch must leave Credits nil so the section is omitted")
	}
}

func TestAttachCreditsSkipsNonReporters(t *testing.T) {
	usage := &provider.UsageStatus{Provider: "plain"}
	attachCredits(t.Context(), detailsOnly{}, usage)
	if usage.Credits != nil {
		t.Error("a provider without CreditReporter must not gain credits")
	}
}

// TestHumanReportShowsCredits proves the human format renders what attachCredits
// attaches: a regression where credits are attached but ignored still fails.
func TestHumanReportShowsCredits(t *testing.T) {
	usage := &provider.UsageStatus{
		Provider:  "fake",
		Primary:   &provider.Window{RemainingPercent: intPtrLocal(85)},
		Secondary: nil,
		Credits:   []provider.Credit{{Status: "available", ExpiresAt: time.Now().Add(time.Hour)}},
	}

	var out, errOut bytes.Buffer
	display := formatter.DisplayOptions{Format: formatter.FormatHuman, RemainingChar: "#", UsedChar: "-"}
	if err := formatter.Emit(&out, &errOut, "fake", usage, provider.OK(), display); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Reload Token", "#001"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("report omits %q:\n%s", want, out.String())
		}
	}
}

func TestHumanFormatFailureWritesNoStdout(t *testing.T) {
	var out, errOut bytes.Buffer
	display := formatter.DisplayOptions{Format: formatter.FormatHuman, RemainingChar: "#", UsedChar: "-"}
	status := provider.Status{Code: provider.StatusConfigError, Details: "boom"}

	if err := formatter.Emit(&out, &errOut, "fake", nil, status, display); !errors.Is(err, formatter.ErrReported) {
		t.Fatalf("Emit() = %v, want ErrReported", err)
	}
	if out.Len() != 0 {
		t.Errorf("stdout = %q, want empty for a failed human report", out.String())
	}
	if !strings.Contains(errOut.String(), "CONFIG_ERROR") {
		t.Errorf("stderr = %q", errOut.String())
	}
}

func TestHumanFormatSkipsNonReporters(t *testing.T) {
	usage := &provider.UsageStatus{Provider: "plain"}
	var out, errOut bytes.Buffer
	display := formatter.DisplayOptions{Format: formatter.FormatHuman, RemainingChar: "#", UsedChar: "-"}

	if err := formatter.Emit(&out, &errOut, "plain", usage, provider.OK(), display); err != nil {
		t.Fatal(err)
	}
	if usage.Credits != nil {
		t.Error("a provider without CreditReporter must not gain credits")
	}
	if !strings.Contains(out.String(), "Query time:") {
		t.Errorf("report missing:\n%s", out.String())
	}
}

func intPtrLocal(v int) *int { return &v }

func writeTokenFile(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "auth.json")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestRunDoesNotLeakRedirectCredentials is the round-2 R12 end-to-end case: a
// rejected redirect still produces a *url.Error wrapping the whole URL, so an
// unsanitised Details field would print a password to stdout and stderr.
func TestRunDoesNotLeakRedirectCredentials(t *testing.T) {
	var origin *httptest.Server
	origin = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Same host and port, but userinfo added: the policy refuses it.
		host := strings.TrimPrefix(origin.URL, "http://")
		http.Redirect(w, r, "http://user:fake-password@"+host+"/usage", http.StatusFound)
	}))
	defer origin.Close()

	path := writeConfigFile(t, "format: json\nproviders:\n  opencode-go:\n    auth: text://fake-token\n    endpoint: "+origin.URL+"/usage\n")

	var stdout, stderr bytes.Buffer
	if err := run(t.Context(), options{configPath: path}, &stdout, &stderr); !errors.Is(err, formatter.ErrReported) {
		t.Fatalf("run() = %v, want ErrReported", err)
	}

	for _, stream := range []string{stdout.String(), stderr.String()} {
		if strings.Contains(stream, "fake-password") {
			t.Errorf("output leaked the redirect password: %q", stream)
		}
		if strings.Contains(stream, "fake-token") {
			t.Errorf("output leaked the credential: %q", stream)
		}
	}

	var document map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &document); err != nil {
		t.Fatalf("stdout is not valid JSON: %v (%q)", err, stdout.String())
	}
	status, ok := document["status"].(map[string]any)
	if !ok || status["code"] != "NETWORK_ERROR" {
		t.Errorf("status = %v, want NETWORK_ERROR", document["status"])
	}
}

// TestResolveCredentialUsesOpenAIDefaultPath covers the conventional location:
// openai falls back to $HOME/.codex/auth.json when auth and the environment are
// both unset, which is the Codex CLI's own file and stays current across the
// refreshes it performs.
func TestResolveCredentialUsesOpenAIDefaultPath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("OPENAI_ACCESS_TOKEN", "")

	dir := filepath.Join(home, ".codex")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	document := `{"tokens":{"access_token":"from-default-path","refresh_token":"ignored"}}`
	if err := os.WriteFile(filepath.Join(dir, "auth.json"), []byte(document), 0o600); err != nil {
		t.Fatal(err)
	}

	creds, err := newCredentialSet()
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.Providers = config.Providers{OpenAI: &config.OpenAI{}}

	// The raw document is returned; build() runs the provider's parser on it.
	credential, err := resolveCredential(t.Context(), &cfg, openai.Spec, creds)
	if err != nil {
		t.Fatalf("resolveCredential() = %v", err)
	}
	if !strings.Contains(credential.Raw(), "from-default-path") {
		t.Errorf("credential = %q", credential.Raw())
	}

	token, err := provider.TokenOrJSON([]byte(credential.Raw()), openai.ParseToken)
	if err != nil {
		t.Fatalf("TokenOrJSON: %v", err)
	}
	if token.Raw() != "from-default-path" {
		t.Errorf("token = %q, want only the access token", token.Raw())
	}
}

func TestResolveCredentialPrecedenceOverDefaultPath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := filepath.Join(home, ".codex")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "auth.json"), []byte(`{"tokens":{"access_token":"from-file"}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	creds, err := newCredentialSet()
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.Providers = config.Providers{OpenAI: &config.OpenAI{}}

	t.Run("environment wins", func(t *testing.T) {
		t.Setenv("OPENAI_ACCESS_TOKEN", "from-env")
		credential, err := resolveCredential(t.Context(), &cfg, openai.Spec, creds)
		if err != nil {
			t.Fatal(err)
		}
		if credential.Raw() != "from-env" {
			t.Errorf("credential = %q, want from-env", credential.Raw())
		}
	})

	t.Run("config wins", func(t *testing.T) {
		t.Setenv("OPENAI_ACCESS_TOKEN", "from-env")
		explicit := cfg
		explicit.Providers = config.Providers{OpenAI: &config.OpenAI{Auth: "text://from-config"}}
		credential, err := resolveCredential(t.Context(), &explicit, openai.Spec, creds)
		if err != nil {
			t.Fatal(err)
		}
		if credential.Raw() != "from-config" {
			t.Errorf("credential = %q, want from-config", credential.Raw())
		}
	})
}

// TestResolveCredentialMissingDefaultPathIsAnError keeps the convenience honest:
// with nothing configured and no file on disk, the error names every source.
func TestResolveCredentialMissingDefaultPathIsAnError(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("OPENAI_ACCESS_TOKEN", "")

	creds, err := newCredentialSet()
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.Providers = config.Providers{OpenAI: &config.OpenAI{}}

	_, err = resolveCredential(t.Context(), &cfg, openai.Spec, creds)
	if err == nil {
		t.Fatal("expected an error")
	}
	status := provider.StatusFrom(err)
	if status.Code != provider.StatusConfigError {
		t.Errorf("code = %q, want CONFIG_ERROR", status.Code)
	}
	for _, want := range []string{"providers.openai.auth", "$OPENAI_ACCESS_TOKEN", ".codex/auth.json"} {
		if !strings.Contains(status.Details, want) {
			t.Errorf("details = %q, missing %q", status.Details, want)
		}
	}
}

// matrixProvider is a provider that reports credits, used through the build seam so
// run()'s format-to-request wiring is exercised end to end.
type matrixProvider struct {
	usageCalls   int
	creditCalls  int
	credits      []provider.Credit
	creditsError error
}

func (m *matrixProvider) Name() string { return "openai" }

func (m *matrixProvider) FetchUsage(context.Context) (*provider.UsageStatus, error) {
	m.usageCalls++
	return &provider.UsageStatus{
		Provider:  "openai",
		Primary:   &provider.Window{RemainingPercent: intPtrLocal(85)},
		Secondary: &provider.Window{RemainingPercent: intPtrLocal(60)},
	}, nil
}

func (m *matrixProvider) FetchCredits(context.Context) ([]provider.Credit, error) {
	m.creditCalls++
	if m.creditsError != nil {
		return nil, m.creditsError
	}
	return m.credits, nil
}

// TestRunFormatCreditMatrix guards the production connection the refactor created:
// one usage request for every format, and a credits request only for human.
func TestRunFormatCreditMatrix(t *testing.T) {
	cases := []struct {
		format       string
		wantCredits  int
		wantInOutput []string
		wantAbsent   []string
	}{
		{"human", 1, []string{"Reload Token", "#001", "5h: 85% remaining"}, nil},
		{"json", 0, []string{`"provider":"openai"`}, []string{"Reload Token"}},
		{"simple", 0, []string{`"text":`}, []string{"Reload Token"}},
		{"text", 0, []string{"5hr:"}, []string{"Reload Token"}},
	}

	for _, tc := range cases {
		t.Run(tc.format, func(t *testing.T) {
			fake := &matrixProvider{credits: []provider.Credit{{
				Status:    "available",
				ExpiresAt: time.Now().Add(24 * time.Hour),
			}}}

			previous := buildProvider
			buildProvider = func(*http.Client, provider.Spec, *config.Config, secret.Secret) (provider.Provider, error) {
				return fake, nil
			}
			t.Cleanup(func() { buildProvider = previous })

			path := writeConfigFile(t, "format: "+tc.format+"\nproviders:\n  openai:\n    auth: text://token\n")

			var stdout, stderr bytes.Buffer
			if err := run(t.Context(), options{configPath: path}, &stdout, &stderr); err != nil {
				t.Fatalf("run() = %v (stderr %q)", err, stderr.String())
			}

			if fake.usageCalls != 1 {
				t.Errorf("usage requests = %d, want 1", fake.usageCalls)
			}
			if fake.creditCalls != tc.wantCredits {
				t.Errorf("credit requests = %d, want %d", fake.creditCalls, tc.wantCredits)
			}
			for _, want := range tc.wantInOutput {
				if !strings.Contains(stdout.String(), want) {
					t.Errorf("stdout missing %q:\n%s", want, stdout.String())
				}
			}
			for _, unwanted := range tc.wantAbsent {
				if strings.Contains(stdout.String(), unwanted) {
					t.Errorf("stdout contains %q:\n%s", unwanted, stdout.String())
				}
			}
		})
	}
}

// TestRunHumanCreditsFailureKeepsUsage: a credits outage must not hide the report,
// and must not claim that no tokens are available.
func TestRunHumanCreditsFailureKeepsUsage(t *testing.T) {
	fake := &matrixProvider{creditsError: errors.New("boom")}

	previous := buildProvider
	buildProvider = func(*http.Client, provider.Spec, *config.Config, secret.Secret) (provider.Provider, error) {
		return fake, nil
	}
	t.Cleanup(func() { buildProvider = previous })

	path := writeConfigFile(t, "format: human\nproviders:\n  openai:\n    auth: text://token\n")

	var stdout, stderr bytes.Buffer
	if err := run(t.Context(), options{configPath: path}, &stdout, &stderr); err != nil {
		t.Fatalf("run() = %v", err)
	}
	if !strings.Contains(stdout.String(), "5h: 85% remaining") {
		t.Errorf("a credits failure destroyed the report:\n%s", stdout.String())
	}
	if strings.Contains(stdout.String(), "Reload Token") {
		t.Errorf("an unavailable endpoint must not read as an empty list:\n%s", stdout.String())
	}
	if fake.creditCalls != 1 {
		t.Errorf("credit requests = %d, want 1", fake.creditCalls)
	}
}
