package provider

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"agent-usage-check/internal/secret"
)

// utf8BOM is stripped before detection: editors and secret managers commonly
// write it, and it makes an otherwise valid document fail json.Valid.
var utf8BOM = []byte{0xEF, 0xBB, 0xBF}

// looksLikeDocument reports whether the value opens like JSON.
func looksLikeDocument(b []byte) bool {
	switch b[0] {
	case '{', '[', '"':
		return true
	}
	return false
}

// TokenOrJSON turns credential material into a token. A credential is stored
// either as a bare key (an environment variable, a text:// payload, a
// single-line secret file) or as a JSON document written by an upstream CLI.
//
// A document that parses as JSON must also parse as the provider's schema:
// sending the document itself as a bearer token would leak its contents to the
// upstream and turn a schema error into an opaque 401. Only non-JSON material is
// used verbatim, which is what a bare key always is.
func TokenOrJSON(raw []byte, parse func([]byte) (string, error)) (secret.Secret, error) {
	trimmed := bytes.TrimSpace(bytes.TrimPrefix(raw, utf8BOM))
	if len(trimmed) == 0 {
		return "", errors.New("credential is empty")
	}

	if !json.Valid(trimmed) {
		// A bare key never opens like JSON, so this shape must be a document. Using
		// it as a bearer token would send refresh tokens and unrelated fields
		// upstream, and a BOM is exactly the kind of prefix that defeats
		// json.Valid without changing what the file is.
		if looksLikeDocument(trimmed) {
			return "", errors.New("credential looks like a JSON document but does not parse")
		}
		return secret.Secret(string(trimmed)), nil
	}

	token, err := parse(trimmed)
	if err == nil {
		if token = strings.TrimSpace(token); token == "" {
			return "", errors.New("credential document contains an empty token")
		}
		return secret.Secret(token), nil
	}

	// A JSON string is a quoted bare key, which secret tooling commonly writes
	// when a value is piped through jq without -r. Unwrap it rather than rejecting
	// a perfectly usable credential.
	var quoted string
	if quoteErr := json.Unmarshal(trimmed, &quoted); quoteErr == nil {
		if unquoted := strings.TrimSpace(quoted); unquoted != "" {
			return secret.Secret(unquoted), nil
		}
		return "", errors.New("credential document contains an empty token")
	}

	// The parser's message describes the schema problem and never contains the
	// document, so it is safe to surface.
	return "", fmt.Errorf("credential document is unusable: %w", err)
}
