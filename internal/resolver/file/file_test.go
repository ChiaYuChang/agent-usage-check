package file

import (
	"context"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"agent-usage-check/internal/resolver"
)

func newResolver(t *testing.T, maxBytes int64) *Resolver {
	t.Helper()
	r, err := New(Options{MaxBytes: maxBytes})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestResolveRegularFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "key")
	if err := os.WriteFile(path, []byte("secret-value\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	r := newResolver(t, 0)
	raw, err := r.Resolve(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != "secret-value\n" {
		t.Errorf("Resolve() = %q, want the file contents verbatim", raw)
	}
}

func TestResolveSymlinkToRegularFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "key")
	if err := os.WriteFile(path, []byte("via-link"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(path, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}

	r := newResolver(t, 0)
	raw, err := r.Resolve(t.Context(), link)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != "via-link" {
		t.Errorf("Resolve() = %q", raw)
	}
}

func TestResolveRejectsDirectory(t *testing.T) {
	dir := t.TempDir()
	r := newResolver(t, 0)
	if _, err := r.Resolve(t.Context(), dir); !errors.Is(err, resolver.ErrResolveFailed) {
		t.Errorf("error = %v, want ErrResolveFailed", err)
	}
}

func TestResolveMissingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "absent")
	r := newResolver(t, 0)
	if _, err := r.Resolve(t.Context(), path); !errors.Is(err, resolver.ErrResolveFailed) {
		t.Errorf("error = %v, want ErrResolveFailed", err)
	}
}

func TestResolveSizeLimit(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "key")
	if err := os.WriteFile(path, []byte("0123456789"), 0o600); err != nil {
		t.Fatal(err)
	}

	small := newResolver(t, 4)
	if _, err := small.Resolve(t.Context(), path); !errors.Is(err, resolver.ErrResolveFailed) {
		t.Errorf("oversized read = %v, want ErrResolveFailed", err)
	}

	exact := newResolver(t, 10)
	if _, err := exact.Resolve(t.Context(), path); err != nil {
		t.Errorf("exact-size read = %v", err)
	}
}

func TestNewRejectsUnboundedLimits(t *testing.T) {
	for _, maxBytes := range []int64{-1, math.MaxInt64, MaxAllowedBytes + 1} {
		if _, err := New(Options{MaxBytes: maxBytes}); err == nil {
			t.Errorf("New(MaxBytes=%d) accepted an invalid limit", maxBytes)
		}
	}
	if _, err := New(Options{MaxBytes: MaxAllowedBytes}); err != nil {
		t.Errorf("New(MaxBytes=MaxAllowedBytes) = %v", err)
	}
}

func TestValidateTarget(t *testing.T) {
	r := newResolver(t, 0)

	valid := []string{"/etc/x", "/run/secrets/zen", "/tmp/with space/key"}
	for _, target := range valid {
		if err := r.ValidateTarget(target); err != nil {
			t.Errorf("ValidateTarget(%q) = %v", target, err)
		}
	}

	invalid := []string{
		"",
		"rel/x",
		"~/x",
		"/etc/../shadow",
		"/etc/",
		"/etc/x?q",
		"/etc/x#f",
		"/etc/\x00x",
	}
	for _, target := range invalid {
		if err := r.ValidateTarget(target); !errors.Is(err, resolver.ErrInvalidRef) {
			t.Errorf("ValidateTarget(%q) = %v, want ErrInvalidRef", target, err)
		}
	}
}

func TestResolveContext(t *testing.T) {
	path := filepath.Join(t.TempDir(), "key")
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := newResolver(t, 0)

	var nilCtx context.Context
	if _, err := r.Resolve(nilCtx, path); !errors.Is(err, resolver.ErrResolveFailed) {
		t.Error("nil context accepted")
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := r.Resolve(ctx, path); !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want context.Canceled", err)
	}
}

func TestResolveNilResolver(t *testing.T) {
	var r *Resolver
	if _, err := r.Resolve(t.Context(), "/etc/x"); !errors.Is(err, resolver.ErrResolveFailed) {
		t.Errorf("error = %v", err)
	}
}

// TestFIFODoesNotBlock ensures the non-blocking open plus the regular-file
// admission check keep a swapped FIFO from hanging the caller.
func TestFIFODoesNotBlock(t *testing.T) {
	dir := t.TempDir()
	fifo := filepath.Join(dir, "fifo")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skipf("mkfifo unavailable: %v", err)
	}

	r := newResolver(t, 0)
	assertFast(t, r, fifo, "fifo")

	// Replace a regular file with a symlink to the FIFO.
	alias := filepath.Join(dir, "alias")
	if err := os.WriteFile(alias, []byte("regular"), 0o600); err != nil {
		t.Fatal(err)
	}
	swap := filepath.Join(dir, "swap")
	if err := os.Symlink(fifo, swap); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := os.Rename(swap, alias); err != nil {
		t.Fatal(err)
	}
	assertFast(t, r, alias, "swapped alias")
}

func assertFast(t *testing.T, r *Resolver, target, label string) {
	t.Helper()

	done := make(chan error, 1)
	go func() { _, err := r.Resolve(t.Context(), target); done <- err }()

	select {
	case err := <-done:
		if !errors.Is(err, resolver.ErrResolveFailed) {
			t.Errorf("%s: error = %v, want ErrResolveFailed", label, err)
		}
	case <-time.After(time.Second):
		// Unblock a broken blocking-open implementation so this negative test
		// cannot leave a stuck goroutine behind.
		if fd, err := os.OpenFile(target, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
			_ = fd.Close()
		}
		t.Fatalf("%s: resolve blocked on a FIFO", label)
	}
}

func TestResolveDoesNotEchoContentsInErrors(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "key")
	const payload = "super-secret-payload"
	if err := os.WriteFile(path, []byte(payload), 0o600); err != nil {
		t.Fatal(err)
	}

	r := newResolver(t, 4)
	_, err := r.Resolve(t.Context(), path)
	if err == nil {
		t.Fatal("expected an error")
	}
	if strings.Contains(err.Error(), payload) {
		t.Fatalf("error leaked file contents: %v", err)
	}
}
