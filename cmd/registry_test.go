package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"agent-usage-check/internal/config"
	"agent-usage-check/internal/formatter"
	"agent-usage-check/internal/provider"
	"agent-usage-check/internal/provider/agy"
	"agent-usage-check/internal/secret"
)

func TestRegistryNamesAreUniqueAndComplete(t *testing.T) {
	seen := map[string]bool{}
	for _, item := range entries(&http.Client{}) {
		if item.Spec.Name == "" {
			t.Fatal("empty Spec.Name")
		}
		if seen[item.Spec.Name] {
			t.Errorf("duplicate Spec.Name %q", item.Spec.Name)
		}
		seen[item.Spec.Name] = true
		if item.Build == nil {
			t.Errorf("%s has no builder", item.Spec.Name)
		}
	}

	for _, want := range []string{"openai", "agy", "opencode-go"} {
		if !seen[want] {
			t.Errorf("provider %q is not registered", want)
		}
	}
}

// TestSpecNamesMatchConfigYAMLKeys is the guard for the only mapping the
// compiler cannot check: Spec.Name must match a providers.<name> yaml key.
func TestSpecNamesMatchConfigYAMLKeys(t *testing.T) {
	for _, item := range entries(&http.Client{}) {
		doc := "providers:\n  " + item.Spec.Name + ":\n    enabled: true\n"

		var cfg config.Config
		decoder := yaml.NewDecoder(strings.NewReader(doc))
		decoder.KnownFields(true)
		if err := decoder.Decode(&cfg); err != nil {
			t.Errorf("Spec.Name %q has no matching yaml key: %v", item.Spec.Name, err)
		}
	}
}

func TestFormatConstantsMatchConfig(t *testing.T) {
	if config.FormatJSON != string(formatter.FormatJSON) {
		t.Errorf("config.FormatJSON %q != formatter.FormatJSON %q", config.FormatJSON, formatter.FormatJSON)
	}
	if config.FormatSimple != string(formatter.FormatSimple) {
		t.Errorf("config.FormatSimple %q != formatter.FormatSimple %q", config.FormatSimple, formatter.FormatSimple)
	}
	if config.FormatText != string(formatter.FormatText) {
		t.Errorf("config.FormatText %q != formatter.FormatText %q", config.FormatText, formatter.FormatText)
	}
}

// TestRegistryBuildsEveryProvider proves each builder accepts a minimal valid
// configuration, so a new provider cannot be registered without wiring it.
func TestRegistryBuildsEveryProvider(t *testing.T) {
	cfg := config.Default()
	cfg.Providers = config.Providers{
		OpenAI:     &config.OpenAI{Auth: "text://token"},
		Agy:        &config.Agy{},
		OpenCodeGo: &config.OpenCodeGo{Auth: "text://token"},
	}

	for _, item := range entries(&http.Client{}) {
		client := &http.Client{}
		impl, err := build(client, item.Spec, &cfg, "token")
		if err != nil {
			t.Errorf("%s: %v", item.Spec.Name, err)
			continue
		}
		if impl.Name() != item.Spec.Name {
			t.Errorf("built %q for Spec.Name %q", impl.Name(), item.Spec.Name)
		}
	}
}

func TestRegistryMissingBlockIsAnError(t *testing.T) {
	cfg := config.Default()
	for _, item := range entries(&http.Client{}) {
		if _, err := build(&http.Client{}, item.Spec, &cfg, "token"); err == nil {
			t.Errorf("%s built without a configuration block", item.Spec.Name)
		}
	}
}

func TestJSONProviderFieldUsesSpecName(t *testing.T) {
	// The failure path must still name the provider that failed.
	status := provider.Status{Code: provider.StatusUnauthorized, Details: "HTTP 401"}
	blob, err := json.Marshal(formatter.NewJSON("opencode-go", nil, status, formatter.DisplayOptions{}))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(blob), `"provider":"opencode-go"`) {
		t.Errorf("output = %s", blob)
	}
}

// TestBuildAgyCarriesArgs is the only place the config reaches the provider: a key
// that is parsed but never forwarded is silently a no-op.
func TestBuildAgyCarriesArgs(t *testing.T) {
	spec, ok := lookupSpec(&http.Client{}, "agy")
	if !ok {
		t.Fatal("agy is not registered")
	}

	want := []string{"-p", "/usage", "-output-format", "json"}
	cfg := &config.Config{}
	cfg.Providers.Agy = &config.Agy{Args: want}

	built, err := build(&http.Client{}, spec, cfg, secret.Secret(""))
	if err != nil {
		t.Fatalf("build failed: %v", err)
	}
	p, ok := built.(*agy.Provider)
	if !ok {
		t.Fatalf("build returned %T, want *agy.Provider", built)
	}
	if strings.Join(p.Args, " ") != strings.Join(want, " ") {
		t.Errorf("Args = %q, want %q", p.Args, want)
	}
}
