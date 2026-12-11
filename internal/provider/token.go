package provider

import (
	"errors"
	"strings"

	"agent-usage-check/internal/secret"
)

// TokenOrJSON turns credential material into a token. A credential is stored
// either as a bare key (an environment variable, a text:// payload, a
// single-line secret file) or as a JSON document written by an upstream CLI.
// The provider's own parser is tried first; anything it cannot parse is used
// verbatim. A bare key is never valid JSON, so the fallback cannot mask a
// document that should have parsed.
func TokenOrJSON(raw []byte, parse func([]byte) (string, error)) (secret.Secret, error) {
	if len(raw) == 0 {
		return "", errors.New("credential is empty")
	}
	if token, err := parse(raw); err == nil {
		if token = strings.TrimSpace(token); token != "" {
			return secret.Secret(token), nil
		}
	}
	fallback := strings.TrimSpace(string(raw))
	if fallback == "" {
		return "", errors.New("credential is empty")
	}
	return secret.Secret(fallback), nil
}
