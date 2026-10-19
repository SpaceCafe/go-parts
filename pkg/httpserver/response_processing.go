package httpserver

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
)

var errJSONBodyEncoding = errors.New("httpserver: failed to encode JSON body")

// ErrJSONBodyEncoding carries status 500, so a handler can pass StatusCode(err) to Abort.
var ErrJSONBodyEncoding = WithStatus(errJSONBodyEncoding, ErrInternalServerError)

// WriteJSONBody encodes data as JSON and writes it with status code. The body is encoded into a
// buffer before anything is sent, so on an encoding error (ErrJSONBodyEncoding) the response is
// still untouched and the caller can pass the error to Abort. An error from the final write means
// the client is gone; the response has started then, so Abort would only drop the connection.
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
		return fmt.Errorf("httpserver: failed to write JSON body: %w", err)
	}

	return nil
}
