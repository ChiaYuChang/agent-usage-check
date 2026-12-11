package provider

import (
	"errors"
	"fmt"
	"net/http"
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

// StatusError maps a non-2xx HTTP response onto a Status. The response body is
// deliberately ignored: upstream error payloads are not trustworthy, and they
// must never end up in our diagnostics.
func StatusError(resp *http.Response) *Status {
	if resp == nil {
		return &Status{Code: StatusInternal, Details: "nil response"}
	}

	switch resp.StatusCode {
	case http.StatusUnauthorized:
		return &Status{Code: StatusUnauthorized, Details: "HTTP 401, credential rejected"}
	case http.StatusForbidden:
		return &Status{Code: StatusForbidden, Details: "HTTP 403, no active subscription for this credential"}
	case http.StatusNotFound:
		return &Status{Code: StatusNotFound, Details: "HTTP 404, endpoint may have moved"}
	case http.StatusTooManyRequests:
		status := &Status{Code: StatusRateLimited, Details: "HTTP 429, wait before retrying"}
		if wait, ok := retryAfter(resp.Header.Get("Retry-After")); ok && wait > 0 {
			status.Details = fmt.Sprintf("HTTP 429, retry after %s", humanDuration(wait))
		}
		return status
	}

	if resp.StatusCode >= http.StatusInternalServerError {
		return &Status{Code: StatusUpstreamError, Details: fmt.Sprintf("HTTP %d, retry later", resp.StatusCode)}
	}
	return &Status{Code: StatusInternal, Details: fmt.Sprintf("unexpected HTTP status %d", resp.StatusCode)}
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
