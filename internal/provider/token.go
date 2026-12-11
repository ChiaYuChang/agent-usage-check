package provider

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"agent-usage-check/internal/secret"
)

// TokenOrJSON turns credential material into a token. A credential is stored
// either as a bare key (an environment variable, a text:// payload, a
// single-line secret file) or as a JSON document written by an upstream CLI.
//
// A document that parses as JSON must also parse as the provider's schema:
// sending the document itself as a bearer token would leak its contents to the
// upstream and turn a schema error into an opaque 401. Only non-JSON material is
// used verbatim, which is what a bare key always is.
func TokenOrJSON(raw []byte, parse func([]byte) (string, error)) (secret.Secret, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return "", errors.New("credential is empty")
	}

	if !json.Valid(trimmed) {
		return secret.Secret(string(trimmed)), nil
	}

	token, err := parse(trimmed)
	if err != nil {
		// The parser's message never contains the document, so this is safe to
		// surface.
		return "", fmt.Errorf("credential document is unusable: %w", err)
	}
	token = strings.TrimSpace(token)
	if token == "" {
		return "", errors.New("credential document contains an empty token")
	}
	return secret.Secret(token), nil
}
