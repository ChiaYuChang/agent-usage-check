package main

import (
	_ "embed"
	"strings"
)

// The version lives in exactly one place: the VERSION file in this directory.
// It is embedded so a plain `go build ./cmd` reports the real number, default.nix
// reads it for the package version, and the release workflow refuses a tag that
// disagrees with it.
//
//go:embed VERSION
var embeddedVersion string

// version stays overridable at build time with -ldflags "-X main.version=…",
// which the Nix package uses so the derivation's version and the binary's output
// cannot drift.
var version = ""

// effectiveVersion prefers the link-time override, then the embedded file.
func effectiveVersion() string {
	if overridden := strings.TrimSpace(version); overridden != "" {
		return overridden
	}
	if embedded := strings.TrimSpace(embeddedVersion); embedded != "" {
		return embedded
	}
	return "dev"
}
