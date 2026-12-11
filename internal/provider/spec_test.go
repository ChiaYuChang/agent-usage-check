// Package provider_test guards the invariants that span all providers. It is an
// external test package so it may import providers that import provider.
package provider_test

import (
	"net/http"
	"regexp"
	"testing"

	"agent-usage-check/internal/provider"
	"agent-usage-check/internal/provider/agy"
	"agent-usage-check/internal/provider/openai"
	"agent-usage-check/internal/provider/opencodego"
)

var envKeyPattern = regexp.MustCompile(`^[A-Z_][A-Z0-9_]*$`)

// specs pairs each declared Spec with the provider it must describe. Keeping the
// pairing here makes a mismatch a test failure instead of a silent drift.
func specs() map[provider.Spec]provider.Provider {
	client := &http.Client{}
	oai, err := openai.New(openai.Options{Token: "token", HTTP: client})
	if err != nil {
		panic(err)
	}
	antigravity, err := agy.New(agy.Options{Exec: "agy"})
	if err != nil {
		panic(err)
	}
	ocg, err := opencodego.New(opencodego.Options{Token: "key", HTTP: client})
	if err != nil {
		panic(err)
	}
	return map[provider.Spec]provider.Provider{
		openai.Spec:     oai,
		agy.Spec:        antigravity,
		opencodego.Spec: ocg,
	}
}

func TestSpecInvariants(t *testing.T) {
	seen := make(map[string]bool)

	for spec, impl := range specs() {
		if spec.Name == "" {
			t.Fatal("Spec.Name is empty")
		}
		if seen[spec.Name] {
			t.Errorf("duplicate Spec.Name %q", spec.Name)
		}
		seen[spec.Name] = true

		if spec.EnvKey != "" && !envKeyPattern.MatchString(spec.EnvKey) {
			t.Errorf("%s: EnvKey %q is not an environment variable name", spec.Name, spec.EnvKey)
		}
		if spec.EnvKey != "" && spec.CredentialDesc == "" {
			t.Errorf("%s: CredentialDesc must describe the credential when EnvKey is set", spec.Name)
		}

		if got := impl.Name(); got != spec.Name {
			t.Errorf("Spec.Name %q != Provider.Name() %q", spec.Name, got)
		}
	}
}

func TestSpecNamesMatchConfigYAMLKeys(t *testing.T) {
	// The config package keys its providers block by these names. A tag typo
	// would silently leave the block nil, so assert the mapping exists.
	want := map[string]bool{"openai": true, "agy": true, "opencode-go": true}

	for spec := range specs() {
		if !want[spec.Name] {
			t.Errorf("Spec.Name %q has no corresponding config key in this test", spec.Name)
		}
		delete(want, spec.Name)
	}
	for missing := range want {
		t.Errorf("config key %q has no Spec", missing)
	}
}
