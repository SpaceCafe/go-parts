package httpserver

import (
	"errors"
	"net/http"
)

// StatusError is an error that carries an HTTP status code. A service wraps one of the Err*
// constants with fmt.Errorf("...: %w", ErrNotFound), so it stays independent of net/http, and the
// controller maps the result to a response with StatusCode.
type StatusError int

// Client errors (4xx), mirroring the net/http status codes.
const (
	ErrBadRequest                   StatusError = http.StatusBadRequest
	ErrUnauthorized                 StatusError = http.StatusUnauthorized
	ErrPaymentRequired              StatusError = http.StatusPaymentRequired
	ErrForbidden                    StatusError = http.StatusForbidden
	ErrNotFound                     StatusError = http.StatusNotFound
	ErrMethodNotAllowed             StatusError = http.StatusMethodNotAllowed
	ErrNotAcceptable                StatusError = http.StatusNotAcceptable
	ErrProxyAuthRequired            StatusError = http.StatusProxyAuthRequired
	ErrRequestTimeout               StatusError = http.StatusRequestTimeout
	ErrConflict                     StatusError = http.StatusConflict
	ErrGone                         StatusError = http.StatusGone
	ErrLengthRequired               StatusError = http.StatusLengthRequired
	ErrPreconditionFailed           StatusError = http.StatusPreconditionFailed
	ErrRequestEntityTooLarge        StatusError = http.StatusRequestEntityTooLarge
	ErrRequestURITooLong            StatusError = http.StatusRequestURITooLong
	ErrUnsupportedMediaType         StatusError = http.StatusUnsupportedMediaType
	ErrRequestedRangeNotSatisfiable StatusError = http.StatusRequestedRangeNotSatisfiable
	ErrExpectationFailed            StatusError = http.StatusExpectationFailed
	ErrTeapot                       StatusError = http.StatusTeapot
	ErrMisdirectedRequest           StatusError = http.StatusMisdirectedRequest
	ErrUnprocessableEntity          StatusError = http.StatusUnprocessableEntity
	ErrLocked                       StatusError = http.StatusLocked
	ErrFailedDependency             StatusError = http.StatusFailedDependency
	ErrTooEarly                     StatusError = http.StatusTooEarly
	ErrUpgradeRequired              StatusError = http.StatusUpgradeRequired
	ErrPreconditionRequired         StatusError = http.StatusPreconditionRequired
	ErrTooManyRequests              StatusError = http.StatusTooManyRequests
	ErrRequestHeaderFieldsTooLarge  StatusError = http.StatusRequestHeaderFieldsTooLarge
	ErrUnavailableForLegalReasons   StatusError = http.StatusUnavailableForLegalReasons
)

// Server errors (5xx), mirroring the net/http status codes.
const (
	ErrInternalServerError           StatusError = http.StatusInternalServerError
	ErrNotImplemented                StatusError = http.StatusNotImplemented
	ErrBadGateway                    StatusError = http.StatusBadGateway
	ErrServiceUnavailable            StatusError = http.StatusServiceUnavailable
	ErrGatewayTimeout                StatusError = http.StatusGatewayTimeout
	ErrHTTPVersionNotSupported       StatusError = http.StatusHTTPVersionNotSupported
	ErrVariantAlsoNegotiates         StatusError = http.StatusVariantAlsoNegotiates
	ErrInsufficientStorage           StatusError = http.StatusInsufficientStorage
	ErrLoopDetected                  StatusError = http.StatusLoopDetected
	ErrNotExtended                   StatusError = http.StatusNotExtended
	ErrNetworkAuthenticationRequired StatusError = http.StatusNetworkAuthenticationRequired
)

// Error returns the standard status text, such as "Not Found".
func (e StatusError) Error() string {
	return http.StatusText(int(e))
}

// withStatusError attaches a StatusError to an error without changing its message.
type withStatusError struct {
	err    error
	status StatusError
}

// WithStatus attaches status to err, so StatusCode reports it while Error still returns err's own
// message. A StatusError already inside err takes precedence, because errors.As visits err before
// status. A nil err returns nil.
func WithStatus(err error, status StatusError) error {
	if err == nil {
		return nil
	}

	return &withStatusError{err: err, status: status}
}

// Error returns the message of the wrapped error.
func (w *withStatusError) Error() string {
	return w.err.Error()
}

// Unwrap exposes the wrapped error first and the status second, so errors.Is and errors.As match
// both.
func (w *withStatusError) Unwrap() []error {
	return []error{w.err, w.status}
}

// StatusCode returns the status code of the outermost StatusError in err's chain. An error without
// one maps to 500, because an unclassified failure must not leak its detail to the client.
func StatusCode(err error) int {
	if statusErr, ok := errors.AsType[StatusError](err); ok {
		return int(statusErr)
	}

	return http.StatusInternalServerError
}
