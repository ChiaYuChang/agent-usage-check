package provider

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func parseDocument(raw []byte) (string, error) {
	type document struct {
		Tokens struct {
			AccessToken string `json:"access_token"`
		} `json:"tokens"`
	}
	var doc document
	if err := json.Unmarshal(raw, &doc); err != nil {
		return "", err
	}
	if doc.Tokens.AccessToken == "" {
		return "", errors.New("tokens.access_token is missing")
	}
	return doc.Tokens.AccessToken, nil
}

// TestTokenOrJSONBareKey covers the environment-variable and text:// shapes.
func TestTokenOrJSONBareKey(t *testing.T) {
	for _, raw := range []string{"sk-live-abc", "  sk-live-abc\n", "a/b==c"} {
		got, err := TokenOrJSON([]byte(raw), parseDocument)
		if err != nil {
			t.Fatalf("TokenOrJSON(%q) = %v", raw, err)
		}
		if got.Raw() != strings.TrimSpace(raw) {
			t.Errorf("TokenOrJSON(%q) = %q, want the bare key", raw, got.Raw())
		}
	}
}

func TestTokenOrJSONParsesDocument(t *testing.T) {
	raw := `{"tokens":{"access_token":"from-document","refresh_token":"ignored"}}`
	got, err := TokenOrJSON([]byte(raw), parseDocument)
	if err != nil {
		t.Fatal(err)
	}
	if got.Raw() != "from-document" {
		t.Errorf("TokenOrJSON() = %q, want from-document", got.Raw())
	}
}

// TestTokenOrJSONRejectsUnusableDocument is the R5 regression: a document that
// parses as JSON but not as the expected schema must be an error, never a token.
// Treating it as a token would send the whole document (including any refresh
// token) to the upstream as a bearer credential.
func TestTokenOrJSONRejectsUnusableDocument(t *testing.T) {
	cases := map[string]string{
		"wrong schema":   `{"unexpected":"fake-secret"}`,
		"refresh only":   `{"tokens":{"refresh_token":"fake-refresh-secret"}}`,
		"empty token":    `{"tokens":{"access_token":"   "}}`,
		"empty document": `{}`,
	}

	for name, raw := range cases {
		got, err := TokenOrJSON([]byte(raw), parseDocument)
		if err == nil {
			t.Errorf("%s: accepted a document as a token: %q", name, got.Raw())
			continue
		}
		if strings.Contains(err.Error(), "fake-secret") || strings.Contains(err.Error(), "fake-refresh-secret") {
			t.Errorf("%s: error echoed the document: %v", name, err)
		}
	}
}

// TestTokenOrJSONUnquotesJSONString covers a bare key that secret tooling wrote
// with quotes, which is not an object but is still a usable credential.
func TestTokenOrJSONUnquotesJSONString(t *testing.T) {
	for _, raw := range []string{`"sk-live-quoted"`, `  "sk-live-quoted"  `} {
		got, err := TokenOrJSON([]byte(raw), parseDocument)
		if err != nil {
			t.Fatalf("TokenOrJSON(%q) = %v", raw, err)
		}
		if got.Raw() != "sk-live-quoted" {
			t.Errorf("TokenOrJSON(%q) = %q, want the unquoted key", raw, got.Raw())
		}
	}

	if _, err := TokenOrJSON([]byte(`""`), parseDocument); err == nil {
		t.Error("empty quoted credential accepted")
	}
}

// TestTokenOrJSONRepeatedBOM covers the round-3 residual: stripping a single BOM
// leaves a second one, which defeats document detection.
func TestTokenOrJSONRepeatedBOM(t *testing.T) {
	body := []byte(`{"tokens":{"access_token":"from-document","refresh_token":"fake-refresh-secret"}}`)
	document := append(append(append([]byte{}, 0xEF, 0xBB, 0xBF), 0xEF, 0xBB, 0xBF), body...)

	got, err := TokenOrJSON(document, parseDocument)
	if err != nil {
		t.Fatalf("double-BOM document rejected: %v", err)
	}
	if got.Raw() != "from-document" {
		t.Errorf("double-BOM document produced %q, want only the access token", got.Raw())
	}
}

// TestTokenOrJSONRejectsNonUTF8 keeps a UTF-16 or NUL-bearing file off the wire.
func TestTokenOrJSONRejectsNonUTF8(t *testing.T) {
	utf16 := []byte{0xFF, 0xFE, '{', 0x00, '"', 0x00, 'r', 0x00, 'e', 0x00, 'f', 0x00, '"', 0x00, ':', 0x00, '1', 0x00, '}', 0x00}
	cases := map[string][]byte{
		"utf16 with marker": utf16,
		"utf16 without":     []byte("{'refresh_token':'fake-secret'}\x00"),
		"embedded nul":      []byte("sk-live\x00-secret"),
	}

	for name, raw := range cases {
		got, err := TokenOrJSON(raw, parseDocument)
		if err == nil {
			t.Errorf("%s: accepted as a token: %q", name, got.Raw())
			continue
		}
		if strings.Contains(err.Error(), "fake-secret") {
			t.Errorf("%s: error echoed the payload: %v", name, err)
		}
	}
}

func TestTokenOrJSONEmpty(t *testing.T) {
	if _, err := TokenOrJSON(nil, parseDocument); err == nil {
		t.Error("nil credential accepted")
	}
	if _, err := TokenOrJSON([]byte("  \n"), parseDocument); err == nil {
		t.Error("blank credential accepted")
	}
}

// TestTokenOrJSONBOMDocument covers a UTF-8 BOM: it defeats json.Valid, and
// treating the file as a bare key would send the whole document — including a
// refresh token — as the bearer credential.
func TestTokenOrJSONBOMDocument(t *testing.T) {
	document := append([]byte{0xEF, 0xBB, 0xBF}, []byte(`{"tokens":{"access_token":"from-document","refresh_token":"fake-refresh-secret"}}`)...)

	got, err := TokenOrJSON(document, parseDocument)
	if err != nil {
		t.Fatalf("BOM document rejected: %v", err)
	}
	if got.Raw() != "from-document" {
		t.Errorf("BOM document produced %q, want only the access token", got.Raw())
	}
}

// TestTokenOrJSONRejectsMalformedDocument covers document-looking input that
// does not parse: sending it as a token leaks the whole payload.
func TestTokenOrJSONRejectsMalformedDocument(t *testing.T) {
	cases := map[string]string{
		"truncated object":   `{"tokens":{"access_token":"fake-secret"`,
		"truncated array":    `[{"refresh_token":"fake-secret"}`,
		"unterminated quote": `"fake-secret`,
		"BOM plus garbage":   "\xef\xbb\xbf{\"refresh_token\":\"fake-secret\"",
	}

	for name, raw := range cases {
		got, err := TokenOrJSON([]byte(raw), parseDocument)
		if err == nil {
			t.Errorf("%s: accepted as a token: %q", name, got.Raw())
			continue
		}
		if strings.Contains(err.Error(), "fake-secret") {
			t.Errorf("%s: error echoed the payload: %v", name, err)
		}
	}
}
