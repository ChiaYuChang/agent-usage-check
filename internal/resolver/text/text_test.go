package text

import (
	"context"
	"errors"
	"testing"

	"agent-usage-check/internal/resolver"
)

func TestResolve(t *testing.T) {
	r := New()

	raw, err := r.Resolve(t.Context(), "sk-a/b==c")
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != "sk-a/b==c" {
		t.Errorf("Resolve() = %q, want the target verbatim (no percent decoding)", raw)
	}
}

func TestValidateTarget(t *testing.T) {
	r := New()

	valid := []string{"sk-live-abc", "a/b==c", "with space inside"}
	for _, target := range valid {
		if err := r.ValidateTarget(target); err != nil {
			t.Errorf("ValidateTarget(%q) = %v", target, err)
		}
	}

	invalid := []string{"", "  ", " sk", "sk ", "sk\rx", "sk\nx"}
	for _, target := range invalid {
		if err := r.ValidateTarget(target); !errors.Is(err, resolver.ErrInvalidRef) {
			t.Errorf("ValidateTarget(%q) = %v, want ErrInvalidRef", target, err)
		}
	}
}

func TestResolveContext(t *testing.T) {
	r := New()

	var nilCtx context.Context
	if _, err := r.Resolve(nilCtx, "x"); !errors.Is(err, resolver.ErrResolveFailed) {
		t.Error("nil context accepted")
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := r.Resolve(ctx, "x"); !errors.Is(err, context.Canceled) {
		t.Error("cancelled context not reported")
	}
}

func TestResolveRejectsInvalidTarget(t *testing.T) {
	r := New()
	if _, err := r.Resolve(t.Context(), " bad"); !errors.Is(err, resolver.ErrInvalidRef) {
		t.Errorf("error = %v", err)
	}
	if _, err := r.Resolve(t.Context(), "line\nbreak"); !errors.Is(err, resolver.ErrInvalidRef) {
		t.Errorf("error = %v", err)
	}
}
