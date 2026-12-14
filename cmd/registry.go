package main

import (
	"errors"
	"fmt"
	"net/http"

	"agent-usage-check/internal/config"
	"agent-usage-check/internal/provider"
	"agent-usage-check/internal/provider/agy"
	"agent-usage-check/internal/provider/openai"
	"agent-usage-check/internal/provider/opencodego"
	"agent-usage-check/internal/secret"
)

// entry pairs a provider's fixed identity with the constructor that builds it.
// Keeping the pairing in one table means a provider cannot be half-registered,
// and Spec.Name is the single name used for --provider, the config key, the
// JSON "provider" field and the error prefix.
type entry struct {
	Spec  provider.Spec
	Build func(*config.Config, secret.Secret) (provider.Provider, error)
}

// entries is the complete provider registry.
func entries(client *http.Client) []entry {
	return []entry{
		{openai.Spec, func(cfg *config.Config, raw secret.Secret) (provider.Provider, error) {
			if cfg.Providers.OpenAI == nil {
				return nil, errors.New("providers.openai: block is missing")
			}
			token, err := provider.TokenOrJSON([]byte(raw.Raw()), openai.ParseToken)
			if err != nil {
				return nil, fmt.Errorf("providers.openai.auth: %w", err)
			}
			return openai.New(openai.Options{Token: token, HTTP: client})
		}},
		{agy.Spec, func(cfg *config.Config, _ secret.Secret) (provider.Provider, error) {
			block := cfg.Providers.Agy
			if block == nil {
				return nil, errors.New("providers.agy: block is missing")
			}
			return agy.New(agy.Options{
				Exec:    block.Exec,
				Group:   block.Group,
				Args:    block.Args,
				Timeout: block.TimeoutDuration(),
			})
		}},
		{opencodego.Spec, func(cfg *config.Config, raw secret.Secret) (provider.Provider, error) {
			block := cfg.Providers.OpenCodeGo
			if block == nil {
				return nil, errors.New("providers.opencode-go: block is missing")
			}
			token, err := provider.TokenOrJSON([]byte(raw.Raw()), opencodego.ParseToken)
			if err != nil {
				return nil, fmt.Errorf("providers.opencode-go.auth: %w", err)
			}
			return opencodego.New(opencodego.Options{
				Endpoint: block.Endpoint,
				Token:    token,
				HTTP:     client,
			})
		}},
	}
}

// specNames lists the canonical provider names in registry order.
func specNames(client *http.Client) []string {
	all := entries(client)
	names := make([]string, 0, len(all))
	for _, item := range all {
		names = append(names, item.Spec.Name)
	}
	return names
}

// lookupSpec finds one provider's fixed identity.
func lookupSpec(client *http.Client, name string) (provider.Spec, bool) {
	for _, item := range entries(client) {
		if item.Spec.Name == name {
			return item.Spec, true
		}
	}
	return provider.Spec{}, false
}

// build constructs the selected provider.
func build(client *http.Client, spec provider.Spec, cfg *config.Config, raw secret.Secret) (provider.Provider, error) {
	for _, item := range entries(client) {
		if item.Spec.Name == spec.Name {
			return item.Build(cfg, raw)
		}
	}
	return nil, fmt.Errorf("provider %q is not registered", spec.Name)
}
