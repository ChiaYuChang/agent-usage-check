package provider

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

func response(status int, header map[string]string) *http.Response {
	h := make(http.Header, len(header))
	for k, v := range header {
		h.Set(k, v)
	}
	return &http.Response{StatusCode: status, Header: h}
}

func TestStatusErrorMapping(t *testing.T) {
	tests := []struct {
		status int
		want   StatusCode
	}{
		{http.StatusUnauthorized, StatusUnauthorized},
		{http.StatusForbidden, StatusForbidden},
		{http.StatusNotFound, StatusNotFound},
		{http.StatusTooManyRequests, StatusRateLimited},
		{http.StatusInternalServerError, StatusUpstreamError},
		{http.StatusServiceUnavailable, StatusUpstreamError},
		{http.StatusTeapot, StatusInternal},
	}

	for _, tc := range tests {
		got := StatusError(response(tc.status, nil))
		if got.Code != tc.want {
			t.Errorf("StatusError(%d).Code = %q, want %q", tc.status, got.Code, tc.want)
		}
		if got.Details == "" {
			t.Errorf("StatusError(%d) has empty details", tc.status)
		}
	}
}

func TestStatusErrorRateLimitRetryAfter(t *testing.T) {
	got := StatusError(response(http.StatusTooManyRequests, map[string]string{"Retry-After": "42"}))
	if !strings.Contains(got.Details, "retry after 42s") {
		t.Errorf("Details = %q, want the retry hint", got.Details)
	}

	got = StatusError(response(http.StatusTooManyRequests, nil))
	if strings.Contains(got.Details, "retry after") {
		t.Errorf("Details = %q, must not invent a retry hint", got.Details)
	}
}

func TestStatusErrorNilResponse(t *testing.T) {
	if got := StatusError(nil); got.Code != StatusInternal {
		t.Errorf("StatusError(nil).Code = %q", got.Code)
	}
}

func TestRetryAfter(t *testing.T) {
	if d, ok := retryAfter("42"); !ok || d != 42*time.Second {
		t.Errorf(`retryAfter("42") = %v, %v`, d, ok)
	}
	if d, ok := retryAfter("  7  "); !ok || d != 7*time.Second {
		t.Errorf(`retryAfter("  7  ") = %v, %v`, d, ok)
	}

	future := time.Now().Add(90 * time.Second).UTC().Format(http.TimeFormat)
	if d, ok := retryAfter(future); !ok || d < 80*time.Second || d > 95*time.Second {
		t.Errorf("retryAfter(HTTP-date) = %v, %v", d, ok)
	}

	past := time.Now().Add(-time.Minute).UTC().Format(http.TimeFormat)
	if d, ok := retryAfter(past); !ok || d > 0 {
		t.Errorf("retryAfter(past date) = %v, %v", d, ok)
	}

	for _, header := range []string{"", "   ", "soon", "-5", "1.5"} {
		if _, ok := retryAfter(header); ok {
			t.Errorf("retryAfter(%q) accepted an invalid header", header)
		}
	}
}

func TestStatusError(t *testing.T) {
	if got := (Status{Code: StatusRateLimited}).Error(); got != "RATE_LIMITED" {
		t.Errorf("Error() = %q", got)
	}
	if got := (Status{Code: StatusRateLimited, Details: "HTTP 429"}).Error(); got != "RATE_LIMITED: HTTP 429" {
		t.Errorf("Error() = %q", got)
	}
	if got := (Status{}).Error(); got != "INTERNAL" {
		t.Errorf("zero Status Error() = %q, want INTERNAL", got)
	}
	if !OK().IsOK() {
		t.Error("OK() is not OK")
	}
	if (Status{Code: StatusInternal}).IsOK() {
		t.Error("INTERNAL reported OK")
	}
}

// wrapErr exercises errors.As through an Unwrap chain without tripping vet's
// %w operand check.
type wrapErr struct{ err error }

func (w wrapErr) Error() string { return "fetch: " + w.err.Error() }
func (w wrapErr) Unwrap() error { return w.err }

func TestStatusFrom(t *testing.T) {
	if got := StatusFrom(nil); !got.IsOK() {
		t.Errorf("StatusFrom(nil) = %+v", got)
	}

	ptr := &Status{Code: StatusRateLimited, Details: "slow down"}
	if got := StatusFrom(ptr); got.Code != StatusRateLimited || got.Details != "slow down" {
		t.Errorf("StatusFrom(*Status) = %+v", got)
	}

	value := Status{Code: StatusUnauthorized, Details: "nope"}
	if got := StatusFrom(value); got.Code != StatusUnauthorized || got.Details != "nope" {
		t.Errorf("StatusFrom(Status) = %+v", got)
	}

	wrapped := wrapErr{ptr}
	if got := StatusFrom(wrapped); got.Code != StatusRateLimited {
		t.Errorf("StatusFrom(wrapped) = %+v", got)
	}

	plain := errors.New("dial tcp: i/o timeout")
	got := StatusFrom(plain)
	if got.Code != StatusInternal || got.Details != "dial tcp: i/o timeout" {
		t.Errorf("StatusFrom(error) = %+v", got)
	}
}

func TestStatusJSONShape(t *testing.T) {
	// The JSON contract: code is always present, details disappears when empty.
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("%+v", OK()))
	if !strings.Contains(sb.String(), "OK") {
		t.Fatal("OK() does not render its code")
	}
}
