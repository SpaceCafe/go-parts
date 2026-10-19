package httpserver

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
)

var (
	errJSONBodyEncoding = errors.New("httpserver: failed to encode JSON body")

	// ErrJSONBodyEncoding carries status 500, so a handler can pass StatusCode(err) to Abort.
	ErrJSONBodyEncoding = WithStatus(errJSONBodyEncoding, ErrInternalServerError)

	// ErrResponseWrite is returned when sending the response fails, typically because the client is
	// gone. The response has started then, so Abort aborts the connection instead of writing an
	// error response.
	ErrResponseWrite = errors.New("httpserver: failed to write response")
)

// ServeJSON writes data as JSON with code and ends the request. It answers an encoding error with
// Abort (500), and a failed write, when the client is gone, by aborting the connection. Use it as
// the last statement of a handler; use WriteJSONBody to handle errors yourself.
func ServeJSON(resp http.ResponseWriter, req *http.Request, code int, data any) {
	err := WriteJSONBody(resp, code, data)
	if err != nil {
		Abort(resp, req, StatusCode(err), err)
	}
}

// WriteJSONBody encodes data as JSON and writes it with status code. The body is encoded into a
// buffer before anything is sent, so on an encoding error (ErrJSONBodyEncoding) the response is
// still untouched. A failed write returns ErrResponseWrite. Pass either error to Abort, which
// answers each correctly; ServeJSON does this for you.
func WriteJSONBody(resp http.ResponseWriter, code int, data any) error {
	var buf bytes.Buffer

	err := json.NewEncoder(&buf).Encode(data)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrJSONBodyEncoding, err)
	}

	resp.Header().Set("Content-Type", "application/json; charset=utf-8")
	resp.WriteHeader(code)

	_, err = buf.WriteTo(resp)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrResponseWrite, err)
	}

	return nil
}
