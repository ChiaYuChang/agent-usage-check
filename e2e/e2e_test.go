// Package e2e runs the compiled binary as a child process.
//
// The in-process tests under cmd/ call run() directly, which deliberately leaves
// main() — flag parsing, exit codes and the "print the reason once" rule —
// untouched. Those are part of the documented contract, so they are checked here
// against the real executable, which this package builds once in TestMain.
package e2e

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

var binaryPath string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "agent-usage-check-e2e")
	if err != nil {
		fmt.Fprintln(os.Stderr, "e2e: cannot create temp dir:", err)
		os.Exit(1)
	}

	binaryPath = filepath.Join(dir, "agent-usage-check")
	build := exec.Command("go", "build", "-o", binaryPath, "agent-usage-check/cmd")
	build.Stderr = os.Stderr
	if err := build.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "e2e: cannot build the binary:", err)
		_ = os.RemoveAll(dir)
		os.Exit(1)
	}

	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

func runBinary(t *testing.T, args ...string) (stdout, stderr string, exitCode int) {
	t.Helper()

	cmd := exec.CommandContext(t.Context(), binaryPath, args...)
	var out, errOut strings.Builder
	cmd.Stdout = &out
	cmd.Stderr = &errOut

	err := cmd.Run()
	exitCode = 0
	if err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			t.Fatalf("run %v: %v", args, err)
		}
		exitCode = exitErr.ExitCode()
	}
	return out.String(), errOut.String(), exitCode
}

func writeTempConfig(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestE2EVersion proves the version is embedded: the binary is built here without
// any -ldflags, so the printed value must come from cmd/VERSION.
func TestE2EVersion(t *testing.T) {
	fileVersion, err := os.ReadFile("../cmd/VERSION")
	if err != nil {
		t.Fatalf("read cmd/VERSION: %v", err)
	}

	stdout, stderr, code := runBinary(t, "--version")
	if code != 0 {
		t.Fatalf("exit = %d, want 0", code)
	}
	want := "agent-usage-check " + strings.TrimSpace(string(fileVersion))
	if strings.TrimSpace(stdout) != want {
		t.Errorf("stdout = %q, want %q", stdout, want)
	}
	if stderr != "" {
		t.Errorf("stderr = %q, want empty", stderr)
	}
}

func TestE2EUsageErrors(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want string
	}{
		{"unknown flag", []string{"--bogus"}, "flag provided but not defined"},
		{"stray argument", []string{"extra"}, "unexpected argument"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stdout, stderr, code := runBinary(t, tc.args...)
			if code != 2 {
				t.Errorf("exit = %d, want 2", code)
			}
			if !strings.Contains(stderr, tc.want) {
				t.Errorf("stderr = %q, want it to mention %q", stderr, tc.want)
			}
			if stdout != "" {
				t.Errorf("stdout = %q, want empty", stdout)
			}
		})
	}
}

func TestE2EMissingExplicitConfig(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "absent.yaml")
	stdout, stderr, code := runBinary(t, "--config", missing)

	if code != 1 {
		t.Errorf("exit = %d, want 1", code)
	}
	if stdout != "" {
		t.Errorf("stdout = %q, want empty: the format is not yet known", stdout)
	}
	if !strings.Contains(stderr, "absent.yaml") {
		t.Errorf("stderr = %q", stderr)
	}
}

func TestE2EUnparsableConfig(t *testing.T) {
	path := writeTempConfig(t, "dispay:\n  mode: remaining\n")
	stdout, stderr, code := runBinary(t, "--config", path)

	if code != 1 {
		t.Errorf("exit = %d, want 1", code)
	}
	if stdout != "" {
		t.Errorf("stdout = %q, want empty", stdout)
	}
	if !strings.Contains(stderr, "dispay") {
		t.Errorf("stderr = %q, want the offending key", stderr)
	}
	if got := strings.Count(stderr, "dispay"); got != 1 {
		t.Errorf("the diagnostic appears %d times: %q", got, stderr)
	}
}

func TestE2ECredentialFailureIsParseable(t *testing.T) {
	t.Setenv("OPENCODE_API_KEY", "")
	path := writeTempConfig(t, "format: json\nproviders:\n  opencode-go: { }\n")

	stdout, stderr, code := runBinary(t, "--config", path)
	if code != 1 {
		t.Errorf("exit = %d, want 1", code)
	}

	var document map[string]any
	if err := json.Unmarshal([]byte(stdout), &document); err != nil {
		t.Fatalf("stdout is not valid JSON: %v (%q)", err, stdout)
	}
	status, ok := document["status"].(map[string]any)
	if !ok || status["code"] != "CONFIG_ERROR" {
		t.Errorf("status = %v, want CONFIG_ERROR", document["status"])
	}
	if got := strings.Count(stderr, "CONFIG_ERROR"); got != 1 {
		t.Errorf("the reason appears %d times on stderr: %q", got, stderr)
	}
}

func TestE2ESuccessAgainstLocalServer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer test-token" {
			t.Errorf("Authorization = %q", got)
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"usage":{
			"rolling":{"percent":12,"resetsAt":"2026-12-12T09:29:20Z"},
			"weekly":{"percent":34,"resetsAt":"2026-12-14T00:00:00Z"},
			"monthly":{"percent":56,"resetsAt":"2027-01-10T09:42:56Z"}}}`))
	}))
	defer server.Close()

	path := writeTempConfig(t, "format: json\ndisplay:\n  reset: absolute\nproviders:\n  opencode-go:\n    auth: text://test-token\n    endpoint: "+server.URL+"\n")

	stdout, stderr, code := runBinary(t, "--config", path)
	if code != 0 {
		t.Fatalf("exit = %d, want 0 (stderr %q)", code, stderr)
	}

	var document map[string]any
	if err := json.Unmarshal([]byte(stdout), &document); err != nil {
		t.Fatalf("stdout is not valid JSON: %v (%q)", err, stdout)
	}
	if document["provider"] != "opencode-go" {
		t.Errorf("provider = %v", document["provider"])
	}
	remaining, ok := document["remaining"].([]any)
	if !ok || len(remaining) != 1 {
		t.Fatalf("remaining = %v", document["remaining"])
	}
	window := remaining[0].(map[string]any)
	for key, want := range map[string]float64{"5h": 88, "1w": 66, "1m": 44} {
		if window[key] != want {
			t.Errorf("remaining[%q] = %v, want %v", key, window[key], want)
		}
	}
	if stderr != "" {
		t.Errorf("stderr = %q, want empty", stderr)
	}
	if strings.Contains(stdout, "test-token") {
		t.Error("stdout leaked the credential")
	}

	// Reset times reach the JSON; they used to be dropped while the report showed them.
	for _, want := range []string{
		`"reset":{"5h":"2026-12-12T09:29:20Z","1w":"2026-12-14T00:00:00Z","1m":"2027-01-10T09:42:56Z"}`,
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("stdout is missing the reset block:\n%s", stdout)
		}
	}
}

func TestE2ETextFormat(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"usage":{"rolling":{"percent":12},"weekly":{"percent":34}}}`))
	}))
	defer server.Close()

	path := writeTempConfig(t, "providers:\n  opencode-go:\n    auth: text://test-token\n    endpoint: "+server.URL+"\n")

	stdout, _, code := runBinary(t, "--config", path, "--format", "text")
	if code != 0 {
		t.Fatalf("exit = %d", code)
	}
	// Remaining 88 and 66, rendered in the fixed-width layout.
	if !strings.Contains(stdout, "5hr:  88%") || !strings.Contains(stdout, "1w:  66%") {
		t.Errorf("stdout = %q", stdout)
	}
	if strings.Contains(stdout, "{") {
		t.Errorf("text format emitted JSON: %q", stdout)
	}
}

// TestE2EHumanFailureWritesNoStdout pins the human-format exception: the report is
// human-facing, so any failure writes stderr only, unlike the machine formats.
func TestE2EHumanFailureWritesNoStdout(t *testing.T) {
	cases := map[string]string{
		"credential failure": "providers:\n  opencode-go:\n    auth: file:///nonexistent/credential\n",
		"fetch failure":      "providers:\n  opencode-go:\n    auth: text://expired\n    endpoint: http://127.0.0.1:1/usage\n",
	}

	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			path := writeTempConfig(t, body)

			stdout, stderr, code := runBinary(t, "--config", path, "--format", "human")
			if code != 1 {
				t.Errorf("exit = %d, want 1", code)
			}
			if stdout != "" {
				t.Errorf("stdout = %q, want empty for a failed detail report", stdout)
			}
			if strings.Count(stderr, "agent-usage-check:") != 1 {
				t.Errorf("the reason must be printed once: %q", stderr)
			}
		})
	}
}

func TestE2EHelpExitsZero(t *testing.T) {
	stdout, stderr, code := runBinary(t, "--help")
	if code != 0 {
		t.Errorf("exit = %d, want 0", code)
	}
	combined := stdout + stderr
	for _, want := range []string{"-config", "-provider", "-format", "-version"} {
		if !strings.Contains(combined, want) {
			t.Errorf("help output missing %q:\n%s", want, combined)
		}
	}
}

// TestE2ERelativeResetIsTheDefault pins the default: a countdown, not a timestamp.
func TestE2ERelativeResetIsTheDefault(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"usage":{"rolling":{"percent":12,"resetsAt":"2099-12-12T09:29:20Z"}}}`))
	}))
	defer server.Close()

	path := writeTempConfig(t, "format: json\nproviders:\n  opencode-go:\n    auth: text://test-token\n    endpoint: "+server.URL+"\n")

	stdout, _, code := runBinary(t, "--config", path)
	if code != 0 {
		t.Fatalf("exit = %d", code)
	}
	if strings.Contains(stdout, "2099-") {
		t.Errorf("the default should be a countdown, got a timestamp:\n%s", stdout)
	}
	if !strings.Contains(stdout, `"reset":{"5h":"`) {
		t.Errorf("no relative reset in:\n%s", stdout)
	}
	if strings.Contains(stdout, "null") {
		t.Errorf("output contains null:\n%s", stdout)
	}
}
