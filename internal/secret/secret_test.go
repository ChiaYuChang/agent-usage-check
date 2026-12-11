package secret

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"
)

const raw = "sk-live-super-secret-token-value"

func TestMaskBuckets(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", ""},
		{"a", "****"},
		{"12345678", "****"},
		{"123456789", "12****89"},
		{"1234567890123456", "12****56"},
		{"12345678901234567", "1234****4567"},
		{"\x00abc", "****"},
		{"ab\x7fc", "****"},
		{"a\nb", "****"},
	}
	for _, c := range cases {
		if got := Mask(c.in); got != c.want {
			t.Errorf("Mask(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestSecretBasics(t *testing.T) {
	var empty Secret
	if !empty.IsEmpty() || empty.Raw() != "" || empty.String() != "" {
		t.Fatal("zero secret is not empty")
	}

	s := Secret(raw)
	if s.IsEmpty() {
		t.Fatal("secret reported empty")
	}
	if s.Raw() != raw {
		t.Fatal("Raw did not return the value")
	}
	if s.String() == raw || !strings.Contains(s.String(), "****") {
		t.Fatalf("String() did not mask: %q", s.String())
	}
}

func TestSecretNeverLeaks(t *testing.T) {
	s := Secret(raw)

	blob, err := json.Marshal(struct {
		Key Secret `json:"key"`
	}{Key: s})
	if err != nil {
		t.Fatal(err)
	}

	var logBuf strings.Builder
	slog.New(slog.NewJSONHandler(&logBuf, nil)).Info("creds", "value", s)

	for _, sink := range []string{
		s.String(),
		fmt.Sprintf("%v", s),
		fmt.Sprintf("%+v", s),
		fmt.Sprintf("%#v", s),
		fmt.Sprint(s.LogValue()),
		string(blob),
		logBuf.String(),
	} {
		if strings.Contains(sink, raw) {
			t.Fatalf("secret leaked through a representation: %q", sink)
		}
	}
}
