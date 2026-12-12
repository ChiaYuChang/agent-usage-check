package main

import (
	"regexp"
	"strings"
	"testing"
)

var semverPattern = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+`)

// TestEmbeddedVersionIsValid keeps cmd/VERSION honest: default.nix derives the
// package version from it and the release workflow compares it with the tag, so a
// malformed value must fail here rather than in a release.
func TestEmbeddedVersionIsValid(t *testing.T) {
	embedded := strings.TrimSpace(embeddedVersion)
	if embedded == "" {
		t.Fatal("cmd/VERSION is empty")
	}
	if !semverPattern.MatchString(embedded) {
		t.Errorf("cmd/VERSION = %q, want MAJOR.MINOR.PATCH", embedded)
	}
	// default.nix removes exactly one trailing newline, so the file must end with
	// at most one. A blank line would put a newline into the package version.
	if strings.Count(embeddedVersion, "\n") > 1 {
		t.Errorf("cmd/VERSION has %d newlines, want at most 1: default.nix removes one",
			strings.Count(embeddedVersion, "\n"))
	}
	if trimmed := strings.TrimRight(embeddedVersion, "\n"); trimmed != strings.TrimSpace(trimmed) {
		t.Errorf("cmd/VERSION = %q, want no surrounding whitespace besides the final newline", embeddedVersion)
	}
}

func TestEffectiveVersion(t *testing.T) {
	original := version
	t.Cleanup(func() { version = original })

	version = ""
	if got, want := effectiveVersion(), strings.TrimSpace(embeddedVersion); got != want {
		t.Errorf("effectiveVersion() = %q, want the embedded %q", got, want)
	}

	version = "9.9.9"
	if got := effectiveVersion(); got != "9.9.9" {
		t.Errorf("effectiveVersion() = %q, want the link-time override", got)
	}

	version = "   "
	if got, want := effectiveVersion(), strings.TrimSpace(embeddedVersion); got != want {
		t.Errorf("blank override = %q, want the embedded %q", got, want)
	}

	// With neither an override nor an embedded value the binary reports "dev", which
	// is what a build outside the normal path produces.
	version = ""
	embedded := embeddedVersion
	embeddedVersion = ""
	t.Cleanup(func() { embeddedVersion = embedded })
	if got := effectiveVersion(); got != "dev" {
		t.Errorf("effectiveVersion() with no version = %q, want dev", got)
	}
}
