// Package file resolves credential references to bounded regular files.
package file

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"
	"syscall"

	"agent-usage-check/internal/pathx"
	"agent-usage-check/internal/resolver"
)

const (
	// Scheme is the file reference scheme.
	Scheme = "file"
	// DefaultMaxBytes bounds a credential file by default.
	DefaultMaxBytes int64 = 64 << 10
	// MaxAllowedBytes is the supported read ceiling.
	MaxAllowedBytes int64 = 1 << 20
)

// Options configures a file resolver.
type Options struct {
	// MaxBytes caps the read size. Zero selects DefaultMaxBytes.
	MaxBytes int64
}

// Resolver reads verified regular files.
type Resolver struct {
	maxBytes int64
}

// New validates the size limit before any max+1 arithmetic can overflow.
func New(opts Options) (*Resolver, error) {
	if opts.MaxBytes < 0 || opts.MaxBytes > MaxAllowedBytes {
		return nil, fmt.Errorf("file: max bytes must be between 0 and %d, got %d", MaxAllowedBytes, opts.MaxBytes)
	}
	if opts.MaxBytes == 0 {
		opts.MaxBytes = DefaultMaxBytes
	}
	return &Resolver{maxBytes: opts.MaxBytes}, nil
}

// ValidateTarget checks path syntax without file I/O.
func (r *Resolver) ValidateTarget(target string) error {
	if err := pathx.ValidateAbs(target); err != nil {
		return fmt.Errorf("%w: %w", resolver.ErrInvalidRef, err)
	}
	if strings.ContainsAny(target, "?#") {
		return fmt.Errorf("%w: %q must not contain '?' or '#'", resolver.ErrInvalidRef, target)
	}
	return nil
}

// Resolve opens non-blocking before the descriptor check, so a FIFO that replaced
// a formerly regular path cannot hang the caller.
func (r *Resolver) Resolve(ctx context.Context, target string) ([]byte, error) {
	if ctx == nil {
		return nil, fmt.Errorf("%w: nil context", resolver.ErrResolveFailed)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if r == nil {
		return nil, fmt.Errorf("%w: nil file resolver", resolver.ErrResolveFailed)
	}
	if err := r.ValidateTarget(target); err != nil {
		return nil, err
	}

	f, err := os.OpenFile(target, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("%w: %w", resolver.ErrResolveFailed, err)
		}
		return nil, fmt.Errorf("%w: %w", resolver.ErrResolveFailed, err)
	}
	defer func() { _ = f.Close() }()

	info, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("%w: stat: %w", resolver.ErrResolveFailed, err)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: %q is not a regular file", resolver.ErrResolveFailed, target)
	}

	data, err := io.ReadAll(io.LimitReader(f, r.maxBytes+1))
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}
	if err != nil {
		return nil, fmt.Errorf("%w: read: %w", resolver.ErrResolveFailed, err)
	}
	if int64(len(data)) > r.maxBytes {
		return nil, fmt.Errorf("%w: %q exceeds %d bytes", resolver.ErrResolveFailed, target, r.maxBytes)
	}
	return data, nil
}
