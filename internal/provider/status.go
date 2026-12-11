package provider

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// StatusCode classifies why a fetch did or did not produce usage data. It
// describes the fetch itself, not the quota state: an exhausted quota is a
// successful fetch whose windows report 100% used.
type StatusCode string

const (
	StatusOK            StatusCode = "OK"
	StatusUnauthorized  StatusCode = "UNAUTHORIZED"
	StatusForbidden     StatusCode = "FORBIDDEN"
	StatusRateLimited   StatusCode = "RATE_LIMITED"
	StatusNotFound      StatusCode = "NOT_FOUND"
	StatusUpstreamError StatusCode = "UPSTREAM_ERROR"
	StatusNetworkError  StatusCode = "NETWORK_ERROR"
	StatusExecFailed    StatusCode = "EXEC_FAILED"
	StatusParseFailed   StatusCode = "PARSE_FAILED"
	StatusConfigError   StatusCode = "CONFIG_ERROR"
	StatusInternal      StatusCode = "INTERNAL"
)

// Status is both the outcome of a fetch and the shape reported in JSON. It is
// an error so providers can return it directly from FetchUsage.
type Status struct {
	Code    StatusCode `json:"code"`
	Details string     `json:"details,omitempty"`
}

// Error implements error. A zero Status reports INTERNAL rather than an empty
// string, because an empty code in output is always a bug.
func (s Status) Error() string {
	code := s.Code
	if code == "" {
		code = StatusInternal
	}
	if s.Details == "" {
		return string(code)
	}
	return string(code) + ": " + s.Details
}

// IsOK reports whether the fetch succeeded.
func (s Status) IsOK() bool { return s.Code == StatusOK }

// OK returns the success status.
func OK() Status { return Status{Code: StatusOK} }

// StatusFrom converts an error into a Status. Anything that is not already a
// Status is reported as INTERNAL with the original message.
func StatusFrom(err error) Status {
	if err == nil {
		return OK()
	}
	var ptr *Status
	if errors.As(err, &ptr) && ptr != nil {
		return *ptr
	}
	var value Status
	if errors.As(err, &value) {
		return value
	}
	return Status{Code: StatusInternal, Details: err.Error()}
}

const (
	// maxErrorBodyBytes bounds how much of an error response we ever read.
	maxErrorBodyBytes = 4 << 10
	// maxErrorDetailRunes bounds the upstream text we echo back.
	maxErrorDetailRunes = 200
)

// upstreamError is the only response shape whose contents we echo. Anything
// else is ignored, so arbitrary upstream text cannot reach our diagnostics.
type upstreamError struct {
	Error struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	} `json:"error"`
}

// NetworkError classifies a transport failure without echoing the request URL.
// A *url.Error wraps the URL, which can carry userinfo or query parameters, so
// only the underlying cause is kept; failing to sanitise here would print a
// password or an api_key into both stdout and stderr.
func NetworkError(err error) *Status {
	detail := "request failed"
	if err != nil {
		cause := err
		var urlErr *url.Error
		if errors.As(err, &urlErr) && urlErr.Err != nil {
			cause = urlErr.Err
		}
		if sanitised := sanitiseUpstream(cause.Error()); sanitised != "" {
			detail = sanitised
		}
	}
	return &Status{Code: StatusNetworkError, Details: detail}
}

// StatusError maps a non-2xx HTTP response onto a Status. It reads a bounded
// slice of the response body to recover the documented error envelope, because
// upstreams often explain the failure better than we can (for example
// api_key_expired with a pointer to where the key is managed). The body is
// consumed; callers must not read it afterwards.
func StatusError(resp *http.Response) *Status {
	if resp == nil {
		return &Status{Code: StatusInternal, Details: "nil response"}
	}

	detail := upstreamDetail(resp)

	switch resp.StatusCode {
	case http.StatusUnauthorized:
		return withUpstream(&Status{Code: StatusUnauthorized, Details: "HTTP 401, credential rejected"}, detail)
	case http.StatusForbidden:
		return withUpstream(&Status{Code: StatusForbidden, Details: "HTTP 403, no active subscription for this credential"}, detail)
	case http.StatusNotFound:
		return withUpstream(&Status{Code: StatusNotFound, Details: "HTTP 404, endpoint may have moved"}, detail)
	case http.StatusTooManyRequests:
		status := &Status{Code: StatusRateLimited, Details: "HTTP 429, wait before retrying"}
		if wait, ok := retryAfter(resp.Header.Get("Retry-After")); ok && wait > 0 {
			status.Details = fmt.Sprintf("HTTP 429, retry after %s", humanDuration(wait))
		}
		return withUpstream(status, detail)
	}

	if resp.StatusCode >= http.StatusInternalServerError {
		return withUpstream(&Status{Code: StatusUpstreamError, Details: fmt.Sprintf("HTTP %d, retry later", resp.StatusCode)}, detail)
	}
	return withUpstream(&Status{Code: StatusInternal, Details: fmt.Sprintf("unexpected HTTP status %d", resp.StatusCode)}, detail)
}

// withUpstream appends the extracted upstream hint, if any.
func withUpstream(status *Status, detail string) *Status {
	if detail != "" {
		status.Details += ": " + detail
	}
	return status
}

// upstreamDetail extracts "type: message" from the documented error envelope.
// A body that does not match is silently ignored rather than echoed.
func upstreamDetail(resp *http.Response) string {
	if resp.Body == nil {
		return ""
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxErrorBodyBytes))
	if err != nil {
		return ""
	}

	var envelope upstreamError
	if err := json.Unmarshal(body, &envelope); err != nil {
		return ""
	}

	parts := make([]string, 0, 2)
	if kind := sanitiseUpstream(envelope.Error.Type); kind != "" {
		parts = append(parts, kind)
	}
	if message := sanitiseUpstream(envelope.Error.Message); message != "" {
		parts = append(parts, message)
	}
	return strings.Join(parts, ": ")
}

// sanitiseUpstream collapses whitespace, drops control runes and truncates, so
// the result is one safe line.
func sanitiseUpstream(s string) string {
	cleaned := strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\r' || r == '\t':
			return ' '
		case r < 0x20 || r == 0x7f:
			return -1
		}
		return r
	}, s)

	cleaned = strings.Join(strings.Fields(cleaned), " ")
	runes := []rune(cleaned)
	if len(runes) > maxErrorDetailRunes {
		return string(runes[:maxErrorDetailRunes]) + "..."
	}
	return cleaned
}

// retryAfter parses the two forms RFC 9110 allows: delta-seconds and HTTP-date.
func retryAfter(header string) (time.Duration, bool) {
	header = strings.TrimSpace(header)
	if header == "" {
		return 0, false
	}
	if seconds, err := strconv.Atoi(header); err == nil {
		if seconds < 0 {
			return 0, false
		}
		return time.Duration(seconds) * time.Second, true
	}
	if at, err := http.ParseTime(header); err == nil {
		wait := time.Until(at)
		if wait <= 0 {
			return 0, true
		}
		return wait.Round(time.Second), true
	}
	return 0, false
}

func humanDuration(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d.Round(time.Second).Seconds()))
	}
	return d.Round(time.Second).String()
}
