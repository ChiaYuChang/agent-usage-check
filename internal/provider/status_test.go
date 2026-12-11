package provider

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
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

func responseWithBody(status int, body string) *http.Response {
	resp := response(status, nil)
	resp.Body = io.NopCloser(strings.NewReader(body))
	return resp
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

func TestStatusErrorSurfacesUpstreamDetail(t *testing.T) {
	body := `{"error":{"type":"authentication_error","code":"api_key_expired","message":"This API key has expired. Create a new API key in OpenCode Console."}}`

	got := StatusError(responseWithBody(http.StatusUnauthorized, body))
	if got.Code != StatusUnauthorized {
		t.Fatalf("Code = %q", got.Code)
	}
	for _, want := range []string{"HTTP 401", "authentication_error", "This API key has expired"} {
		if !strings.Contains(got.Details, want) {
			t.Errorf("Details = %q, missing %q", got.Details, want)
		}
	}
}

func TestStatusErrorIgnoresUnrecognisedBodies(t *testing.T) {
	// Only the documented {error:{type,message}} envelope may be echoed. Plain
	// text and unrelated fields are dropped entirely.
	for _, body := range []string{
		"sk-live-very-secret",
		`{"foo":"sk-live-very-secret"}`,
		`{"error":"sk-live-very-secret"}`,
		`not json at all`,
		``,
	} {
		got := StatusError(responseWithBody(http.StatusUnauthorized, body))
		if strings.Contains(got.Details, "sk-live") {
			t.Errorf("Details echoed the body: %q", got.Details)
		}
		if !strings.HasPrefix(got.Details, "HTTP 401, credential rejected") {
			t.Errorf("Details = %q, want the generic prefix", got.Details)
		}
	}
}

func TestStatusErrorSanitisesAndTruncatesDetail(t *testing.T) {
	long := strings.Repeat("x", maxErrorDetailRunes+50)
	body := `{"error":{"type":"bad\nnews","message":"line one\nline two ` + long + `"}}`

	got := StatusError(responseWithBody(http.StatusForbidden, body))
	if strings.ContainsAny(got.Details, "\n\r") {
		t.Errorf("Details contains a line break: %q", got.Details)
	}
	if !strings.Contains(got.Details, "bad news") {
		t.Errorf("Details = %q, want collapsed whitespace", got.Details)
	}
	if len([]rune(got.Details)) > len(got.Details)-1 && !strings.HasSuffix(got.Details, "...") {
		t.Errorf("long detail was not truncated: %.80q", got.Details)
	}
}

// countingReader records how many bytes were actually pulled from the body.
type countingReader struct {
	reader io.Reader
	read   int
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.reader.Read(p)
	c.read += n
	return n, err
}

func TestStatusErrorBoundedRead(t *testing.T) {
	body := strings.Repeat("y", maxErrorBodyBytes*4)
	counter := &countingReader{reader: strings.NewReader(body)}

	resp := &http.Response{
		StatusCode: http.StatusInternalServerError,
		Header:     make(http.Header),
		Body:       io.NopCloser(counter),
	}
	got := StatusError(resp)

	if got.Code != StatusUpstreamError {
		t.Fatalf("Code = %q", got.Code)
	}
	if counter.read > maxErrorBodyBytes {
		t.Errorf("read %d bytes, want at most %d: the bound is not enforced", counter.read, maxErrorBodyBytes)
	}
	if counter.read == 0 {
		t.Error("read nothing, so the test cannot observe the bound")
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

// TestStatusJSONShape marshals the value. Formatting it with %+v would pass
// even if the JSON field tag were wrong.
func TestStatusJSONShape(t *testing.T) {
	blob, err := json.Marshal(OK())
	if err != nil {
		t.Fatal(err)
	}
	if string(blob) != `{"code":"OK"}` {
		t.Errorf("OK() marshals to %s, want {\"code\":\"OK\"}", blob)
	}

	blob, err = json.Marshal(Status{Code: StatusRateLimited, Details: "HTTP 429"})
	if err != nil {
		t.Fatal(err)
	}
	if string(blob) != `{"code":"RATE_LIMITED","details":"HTTP 429"}` {
		t.Errorf("marshals to %s, want code and details", blob)
	}
}

// TestNetworkErrorHidesURLis the round-2 R12 regression: a *url.Error wraps the
// whole URL, so echoing it puts a password or an api_key into stdout and stderr.
func TestNetworkErrorHidesURL(t *testing.T) {
	cases := map[string]error{
		"userinfo": &url.Error{Op: "Get", URL: "https://user:fake-password@quota.example.test/path", Err: errors.New("refusing redirect that adds credentials")},
		"query":    &url.Error{Op: "Get", URL: "https://quota.example.test/path?api_key=fake-query-secret", Err: errors.New("dial tcp: i/o timeout")},
		"plain":    errors.New("dial tcp: i/o timeout"),
	}

	for name, err := range cases {
		status := NetworkError(err)
		if status.Code != StatusNetworkError {
			t.Errorf("%s: Code = %q", name, status.Code)
		}
		for _, secret := range []string{"fake-password", "fake-query-secret", "https://"} {
			if strings.Contains(status.Details, secret) {
				t.Errorf("%s: Details leaked %q: %q", name, secret, status.Details)
			}
		}
		if strings.TrimSpace(status.Details) == "" {
			t.Errorf("%s: Details is empty, the cause was lost", name)
		}
	}

	if got := NetworkError(nil); got.Code != StatusNetworkError || got.Details == "" {
		t.Errorf("NetworkError(nil) = %+v", got)
	}
}
