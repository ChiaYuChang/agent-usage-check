// Package resolver turns a "scheme://target" credential reference into a
// secret. Scheme implementations live in subpackages and are registered into a
// Set at startup; this package never imports them.
package resolver

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"agent-usage-check/internal/secret"
)

var (
	// ErrInvalidRef marks a malformed reference.
	ErrInvalidRef = errors.New("resolver: invalid reference")
	// ErrUnsupportedScheme marks a scheme that was never registered.
	ErrUnsupportedScheme = errors.New("resolver: unsupported scheme")
	// ErrResolveFailed marks a resolution that could not produce a value.
	ErrResolveFailed = errors.New("resolver: resolve failed")
)

// displayableSchemes have targets that are not themselves secret, so String may
// render them verbatim. Unlisted schemes are masked: adding a scheme must not
// leak a credential by default.
var displayableSchemes = map[string]bool{"file": true}

// Ref identifies a resolver scheme and its opaque target.
type Ref struct {
	Scheme string
	Target string
}

// ParseRef parses "scheme://target" without echoing the raw value in errors.
func ParseRef(raw string) (Ref, error) {
	if raw != strings.TrimSpace(raw) || hasControl(raw) {
		return Ref{}, fmt.Errorf("%w: invalid syntax", ErrInvalidRef)
	}
	scheme, target, ok := strings.Cut(raw, "://")
	if !ok || !ValidScheme(scheme) || target == "" {
		return Ref{}, fmt.Errorf("%w: invalid syntax", ErrInvalidRef)
	}
	return Ref{Scheme: scheme, Target: target}, nil
}

// ValidScheme reports whether s is a lowercase URI scheme without a target.
func ValidScheme(s string) bool {
	if s == "" || s[0] < 'a' || s[0] > 'z' {
		return false
	}
	for i := 1; i < len(s); i++ {
		b := s[i]
		if (b < 'a' || b > 'z') && (b < '0' || b > '9') && b != '+' && b != '-' && b != '.' {
			return false
		}
	}
	return true
}

func hasControl(s string) bool {
	for i := range len(s) {
		if s[i] < 0x20 || s[i] == 0x7f {
			return true
		}
	}
	return false
}

// IsZero reports whether both fields are empty.
func (r Ref) IsZero() bool { return r.Scheme == "" && r.Target == "" }

// String returns a safe rendering: targets of non-displayable schemes are
// masked, so %v never prints a credential.
func (r Ref) String() string {
	if r.IsZero() {
		return ""
	}
	if !displayableSchemes[r.Scheme] {
		return r.Scheme + "://***"
	}
	return r.Raw()
}

// Raw returns the full reference for round-tripping. The explicit name keeps it
// from being used for display by accident.
func (r Ref) Raw() string {
	if r.IsZero() {
		return ""
	}
	return r.Scheme + "://" + r.Target
}

// LogValue never exposes a target that may be a credential.
func (r Ref) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("scheme", r.Scheme),
		slog.Bool("has_target", r.Target != ""),
	)
}

// Resolver validates and resolves one scheme's targets.
type Resolver interface {
	// ValidateTarget checks syntax without performing I/O.
	ValidateTarget(target string) error
	// Resolve returns the credential material behind target.
	Resolve(ctx context.Context, target string) ([]byte, error)
}

// Set holds the registered schemes. Register everything during startup; the set
// must not be modified while it is in use.
type Set struct {
	entries map[string]Resolver
}

// NewSet returns an empty set.
func NewSet() *Set { return &Set{entries: make(map[string]Resolver)} }

// Register adds a scheme. Duplicate registrations are rejected loudly.
func (s *Set) Register(scheme string, r Resolver) error {
	if s == nil || !ValidScheme(scheme) || r == nil {
		return fmt.Errorf("%w: invalid registration", ErrInvalidRef)
	}
	if _, exists := s.entries[scheme]; exists {
		return fmt.Errorf("%w: scheme %q registered twice", ErrInvalidRef, scheme)
	}
	s.entries[scheme] = r
	return nil
}

// Schemes lists the registered schemes in sorted order.
func (s *Set) Schemes() []string {
	if s == nil {
		return nil
	}
	names := make([]string, 0, len(s.entries))
	for name := range s.entries {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

func (s *Set) lookup(ref Ref) (Resolver, error) {
	if s == nil || !ValidScheme(ref.Scheme) || ref.Target == "" {
		return nil, fmt.Errorf("%w: invalid reference", ErrInvalidRef)
	}
	r, ok := s.entries[ref.Scheme]
	if !ok {
		return nil, fmt.Errorf("%w: %s (want %s)", ErrUnsupportedScheme, ref.Scheme, s.wantList())
	}
	return r, nil
}

func (s *Set) wantList() string {
	names := s.Schemes()
	if len(names) == 0 {
		return "no registered schemes"
	}
	for i := range names {
		names[i] += "://"
	}
	return strings.Join(names, " or ")
}

// Validate checks a reference's syntax without performing I/O.
func (s *Set) Validate(ref Ref) error {
	r, err := s.lookup(ref)
	if err != nil {
		return err
	}
	return r.ValidateTarget(ref.Target)
}

// Resolve returns the credential behind ref, trimmed and never empty.
func (s *Set) Resolve(ctx context.Context, ref Ref) (secret.Secret, error) {
	if ctx == nil {
		return "", fmt.Errorf("%w: nil context", ErrResolveFailed)
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	r, err := s.lookup(ref)
	if err != nil {
		return "", err
	}
	data, err := r.Resolve(ctx, ref.Target)
	if err != nil {
		return "", err
	}
	value := strings.TrimSpace(string(bytes.Clone(data)))
	if value == "" {
		return "", fmt.Errorf("%w: %s resolved to an empty value", ErrResolveFailed, ref.Scheme)
	}
	return secret.Secret(value), nil
}

// ResolveString parses and resolves a raw reference.
func (s *Set) ResolveString(ctx context.Context, raw string) (secret.Secret, error) {
	ref, err := ParseRef(raw)
	if err != nil {
		return "", err
	}
	return s.Resolve(ctx, ref)
}
