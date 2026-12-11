// Package text resolves inline credential references.
package text

import (
	"context"
	"fmt"
	"strings"

	"agent-usage-check/internal/resolver"
)

// Scheme is the inline text reference scheme.
const Scheme = "text"

// Resolver returns its target verbatim.
type Resolver struct{}

// New returns an inline resolver.
func New() *Resolver { return &Resolver{} }

// ValidateTarget rejects empty targets and values that would corrupt an HTTP
// header. ParseRef only trims the whole reference, so the whitespace check here
// is what catches "text://  key".
func (r *Resolver) ValidateTarget(target string) error {
	switch {
	case target == "":
		return fmt.Errorf("%w: text target is empty", resolver.ErrInvalidRef)
	case strings.TrimSpace(target) != target:
		return fmt.Errorf("%w: text target has leading or trailing whitespace", resolver.ErrInvalidRef)
	case strings.ContainsAny(target, "\r\n"):
		return fmt.Errorf("%w: text target must not contain a line break", resolver.ErrInvalidRef)
	}
	return nil
}

// Resolve returns the target without trimming: the caller asked for exactly
// these bytes.
func (r *Resolver) Resolve(ctx context.Context, target string) ([]byte, error) {
	if ctx == nil {
		return nil, fmt.Errorf("%w: nil context", resolver.ErrResolveFailed)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := r.ValidateTarget(target); err != nil {
		return nil, err
	}
	return []byte(target), nil
}
