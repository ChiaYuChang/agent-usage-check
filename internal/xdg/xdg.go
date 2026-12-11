// Package xdg resolves the XDG Base Directory locations used by this
// application. It is the only package that reads HOME, and it must be called
// once at startup: the resolved directories never change during a run.
package xdg

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// AppDir is the per-application subdirectory placed under each XDG base.
const AppDir = "agent-usage-check"

// ConfigFile returns the default configuration file path.
func ConfigFile() (string, error) {
	dir, err := ConfigHome()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, AppDir, "config.yaml"), nil
}

// ConfigHome returns $XDG_CONFIG_HOME, falling back to $HOME/.config as
// required by the XDG Base Directory specification.
func ConfigHome() (string, error) {
	return baseDir("XDG_CONFIG_HOME", ".config")
}

// baseDir resolves one XDG base directory without touching the filesystem.
func baseDir(envKey, fallbackRel string) (string, error) {
	if v := strings.TrimSpace(os.Getenv(envKey)); v != "" {
		if !filepath.IsAbs(v) {
			return "", fmt.Errorf("%s must be an absolute path, got %q", envKey, v)
		}
		return filepath.Clean(v), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("neither %s nor HOME is usable: %w", envKey, err)
	}
	if !filepath.IsAbs(home) {
		return "", fmt.Errorf("HOME must be an absolute path, got %q", home)
	}
	return filepath.Join(home, fallbackRel), nil
}
