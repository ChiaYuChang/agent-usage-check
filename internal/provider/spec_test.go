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
//
// The mapping from Spec.Name to a providers.<name> YAML key is guarded by
// cmd/registry_test.go, which decodes real YAML; a hard-coded name set here
// would stay green even if a yaml tag were renamed.
type pair struct {
	spec provider.Spec
	impl provider.Provider
}

// specs pairs each declared Spec with the provider it must describe. A slice, not
// a map: Spec carries a function field and is therefore not comparable.
func specs() []pair {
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
	return []pair{
		{openai.Spec, oai},
		{agy.Spec, antigravity},
		{opencodego.Spec, ocg},
	}
}

func TestSpecInvariants(t *testing.T) {
	seen := make(map[string]bool)

	for _, item := range specs() {
		spec, impl := item.spec, item.impl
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
