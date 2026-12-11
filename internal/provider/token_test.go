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

func TestTokenOrJSONEmpty(t *testing.T) {
	if _, err := TokenOrJSON(nil, parseDocument); err == nil {
		t.Error("nil credential accepted")
	}
	if _, err := TokenOrJSON([]byte("  \n"), parseDocument); err == nil {
		t.Error("blank credential accepted")
	}
}
