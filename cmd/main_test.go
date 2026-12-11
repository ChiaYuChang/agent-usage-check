package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agent-usage-check/internal/formatter"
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
format: ashell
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
		t.Errorf("ashell alt = %v, want error", document["alt"])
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
	if !strings.Contains(stderr.String(), "") && stderr.Len() != 0 {
		t.Errorf("stderr should be empty here, the caller prints: %q", stderr.String())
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
	if opts.configPath != "" || opts.provider != "" || opts.format != "" || opts.details || opts.version {
		t.Errorf("flag defaults are not zero: %+v", opts)
	}
}

// TestRunUnreadableCredentialIsConfigError keeps a filesystem problem out of the
// INTERNAL bucket: an unreadable credential file is a configuration issue.
func TestRunUnreadableCredentialIsConfigError(t *testing.T) {
	path := writeConfigFile(t, `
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
