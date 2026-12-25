package feed

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"time"
)

var (
	ErrNotFeed        = errors.New("no feed was found at that address")
	ErrTooLarge       = errors.New("the response from the site is too large")
	ErrBlockedAddress = errors.New("that address points to a private or reserved network, which is not allowed")
	ErrBadURL         = errors.New("that is not a valid http or https address")

	errRedirects = errors.New("the site redirected too many times")
)

// StatusError reports a non-success HTTP status. Fetch returns it as *StatusError.
type StatusError struct {
	Code       int
	RetryAfter time.Duration
}

func (e *StatusError) Error() string {
	if t := http.StatusText(e.Code); t != "" {
		return fmt.Sprintf("the site answered %d %s", e.Code, t)
	}
	return fmt.Sprintf("the site answered %d", e.Code)
}

// friendly has a message that is safe to show; the cause stays reachable for errors.Is.
type friendly struct {
	msg   string
	cause error
}

func (e *friendly) Error() string { return e.msg }
func (e *friendly) Unwrap() error { return e.cause }

// networkError never repeats the cause's text, which can contain the URL and its credentials.
func networkError(err error) error {
	for _, known := range []error{ErrBlockedAddress, ErrBadURL, errRedirects} {
		if errors.Is(err, known) {
			return known
		}
	}
	var (
		dnsErr  *net.DNSError
		certErr *tls.CertificateVerificationError
		netErr  net.Error
	)
	msg := "could not connect to the site"
	switch {
	case errors.Is(err, context.Canceled):
		msg = "the request was cancelled"
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &netErr) && netErr.Timeout():
		msg = "the site took too long to answer"
	case errors.As(err, &dnsErr):
		msg = "the site's address could not be found"
	case errors.As(err, &certErr):
		msg = "the site's security certificate is not valid"
	}
	return &friendly{msg, err}
}
