package provider

import (
	"errors"
	"net/http"
	"time"
)

// DefaultHTTPTimeout bounds one provider request.
const DefaultHTTPTimeout = 15 * time.Second

// ErrRedirectNotAllowed is returned when a server tries to redirect a
// credential-bearing request.
var ErrRedirectNotAllowed = errors.New("provider: redirects are not allowed")

// NewHTTPClient returns the client used for every provider request.
//
// It refuses redirection outright rather than validating the destination. The
// credential travels in an Authorization header and Go preserves that header on
// a same-host redirect, so checking only the configured endpoint cannot cover
// where a server chooses to send us next. Refusing redirection also keeps the
// "one run, one upstream call" contract exact.
func NewHTTPClient() *http.Client {
	return &http.Client{
		Timeout: DefaultHTTPTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return ErrRedirectNotAllowed
		},
	}
}
