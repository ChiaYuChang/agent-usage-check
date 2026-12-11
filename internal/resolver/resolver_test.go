package resolver

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

// fakeResolver serves a fixed value and records the target it saw.
type fakeResolver struct {
	value    []byte
	err      error
	lastSeen string
}

func (f *fakeResolver) ValidateTarget(target string) error {
	if target == "bad" {
		return fmt.Errorf("%w: bad target", ErrInvalidRef)
	}
	return nil
}

func (f *fakeResolver) Resolve(_ context.Context, target string) ([]byte, error) {
	f.lastSeen = target
	if f.err != nil {
		return nil, f.err
	}
	return f.value, nil
}

func TestParseRef(t *testing.T) {
	valid := map[string]Ref{
		"file:///etc/x":    {Scheme: "file", Target: "/etc/x"},
		"text://sk-a/b==c": {Scheme: "text", Target: "sk-a/b==c"},
		"a+b-c.d://x":      {Scheme: "a+b-c.d", Target: "x"},
	}
	for raw, want := range valid {
		got, err := ParseRef(raw)
		if err != nil {
			t.Fatalf("ParseRef(%q) = %v", raw, err)
		}
		if got != want {
			t.Errorf("ParseRef(%q) = %+v, want %+v", raw, got, want)
		}
	}

	invalid := []string{
		"",
		" env://x",
		"env://x ",
		"env://",
		"env:x",
		"://x",
		"ENV://x",
		"1x://x",
		"env://a\x00b",
		"env://a\nb",
	}
	for _, raw := range invalid {
		if _, err := ParseRef(raw); !errors.Is(err, ErrInvalidRef) {
			t.Errorf("ParseRef(%q) error = %v, want ErrInvalidRef", raw, err)
		}
	}
}

func TestParseRefErrorOmitsTarget(t *testing.T) {
	const secretTarget = "env://sk-live-very-secret"
	_, err := ParseRef(secretTarget + "\n")
	if err == nil {
		t.Fatal("expected an error")
	}
	if strings.Contains(err.Error(), "sk-live") {
		t.Fatalf("error echoed the target: %v", err)
	}
}

func TestRefRendering(t *testing.T) {
	sensitive := Ref{Scheme: "text", Target: "sk-live-very-secret"}
	if got := sensitive.String(); got != "text://***" {
		t.Errorf("String() = %q, want text://***", got)
	}
	if got := sensitive.Raw(); got != "text://sk-live-very-secret" {
		t.Errorf("Raw() = %q", got)
	}
	if strings.Contains(fmt.Sprint(sensitive.LogValue()), "sk-live") {
		t.Error("LogValue leaked the target")
	}
	if strings.Contains(fmt.Sprintf("%v %+v", sensitive, sensitive), "sk-live") {
		t.Error("verb formatting leaked the target")
	}

	path := Ref{Scheme: "file", Target: "/etc/x"}
	if got := path.String(); got != "file:///etc/x" {
		t.Errorf("file String() = %q", got)
	}

	if (Ref{}).String() != "" || (Ref{}).Raw() != "" || !(Ref{}).IsZero() {
		t.Error("zero Ref rendering is wrong")
	}
}

func newSet(t *testing.T) (*Set, *fakeResolver) {
	t.Helper()
	fake := &fakeResolver{value: []byte(" value ")}
	set := NewSet()
	if err := set.Register("fake", fake); err != nil {
		t.Fatal(err)
	}
	return set, fake
}

func TestSetResolve(t *testing.T) {
	set, fake := newSet(t)

	got, err := set.ResolveString(t.Context(), "fake://target")
	if err != nil {
		t.Fatal(err)
	}
	if got.Raw() != "value" {
		t.Errorf("ResolveString() = %q, want trimmed %q", got.Raw(), "value")
	}
	if fake.lastSeen != "target" {
		t.Errorf("resolver saw %q", fake.lastSeen)
	}
}

func TestSetValidate(t *testing.T) {
	set, _ := newSet(t)
	if err := set.Validate(Ref{Scheme: "fake", Target: "ok"}); err != nil {
		t.Errorf("Validate(ok) = %v", err)
	}
	if err := set.Validate(Ref{Scheme: "fake", Target: "bad"}); !errors.Is(err, ErrInvalidRef) {
		t.Errorf("Validate(bad) = %v", err)
	}
}

func TestSetRejectsUnknownScheme(t *testing.T) {
	set, _ := newSet(t)
	_, err := set.Resolve(t.Context(), Ref{Scheme: "other", Target: "x"})
	if !errors.Is(err, ErrUnsupportedScheme) {
		t.Fatalf("error = %v, want ErrUnsupportedScheme", err)
	}
	if !strings.Contains(err.Error(), "fake://") {
		t.Errorf("error does not list supported schemes: %v", err)
	}
}

func TestSetRejectsEmptyValue(t *testing.T) {
	set := NewSet()
	if err := set.Register("blank", &fakeResolver{value: []byte(" \n\t ")}); err != nil {
		t.Fatal(err)
	}
	if _, err := set.Resolve(t.Context(), Ref{Scheme: "blank", Target: "x"}); !errors.Is(err, ErrResolveFailed) {
		t.Fatalf("error = %v, want ErrResolveFailed", err)
	}
}

func TestSetRegistration(t *testing.T) {
	set := NewSet()
	fake := &fakeResolver{}

	if err := set.Register("fake", fake); err != nil {
		t.Fatal(err)
	}
	if err := set.Register("fake", fake); !errors.Is(err, ErrInvalidRef) {
		t.Errorf("duplicate registration = %v", err)
	}
	if err := set.Register("BAD", fake); !errors.Is(err, ErrInvalidRef) {
		t.Errorf("uppercase scheme = %v", err)
	}
	if err := set.Register("nil", nil); !errors.Is(err, ErrInvalidRef) {
		t.Errorf("nil resolver = %v", err)
	}

	var nilSet *Set
	if err := nilSet.Register("fake", fake); !errors.Is(err, ErrInvalidRef) {
		t.Errorf("nil set registration = %v", err)
	}
	if _, err := nilSet.Resolve(t.Context(), Ref{Scheme: "fake", Target: "x"}); !errors.Is(err, ErrInvalidRef) {
		t.Errorf("nil set resolve = %v", err)
	}
	if len(nilSet.Schemes()) != 0 {
		t.Error("nil set reports schemes")
	}
}

func TestSetResolveContext(t *testing.T) {
	set, _ := newSet(t)

	var nilCtx context.Context
	if _, err := set.Resolve(nilCtx, Ref{Scheme: "fake", Target: "x"}); !errors.Is(err, ErrResolveFailed) {
		t.Errorf("nil context = %v, want ErrResolveFailed", err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := set.Resolve(ctx, Ref{Scheme: "fake", Target: "x"}); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled context = %v", err)
	}
}

// TestSetResolveIsolatesEarlierResults checks that a resolver mutating its own
// buffer cannot rewrite a value the caller already received.
func TestSetResolveIsolatesEarlierResults(t *testing.T) {
	set := NewSet()
	shared := &fakeResolver{value: []byte("original")}
	if err := set.Register("fake", shared); err != nil {
		t.Fatal(err)
	}

	first, err := set.Resolve(t.Context(), Ref{Scheme: "fake", Target: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if first.Raw() != "original" {
		t.Fatalf("first result = %q", first.Raw())
	}

	shared.value[0] = 'X'
	if first.Raw() != "original" {
		t.Errorf("mutating the resolver buffer changed an earlier result to %q", first.Raw())
	}
}
