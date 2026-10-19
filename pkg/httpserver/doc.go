// Package httpserver wraps net/http with a configurable server, a router with middleware chains,
// and helpers for reading requests and writing error responses.
//
// HTTPServer starts and stops an http.Server from Config (TLS, timeouts, HTTP/2 and H2C) and fits
// the shutdown package's Trackable interface. Router is an http.ServeMux with global middleware
// and per-group route middleware. Handlers end failed requests with Abort, which logs the error
// and renders it with the configured ErrorRenderer (plain text or RFC 7807 problem details);
// server errors and RedactedError values never reveal their detail to the client.
//
// GetJSONBody, GetFileFromBody, GetFormValue, GetPostFormValue, GetPathValue and GetQueryParam
// read and validate request input; ParseForm parses form bodies and reports errors that the form
// getters would discard. Request bodies are not limited here; see middleware.MaxBodySize.
// ServeJSON writes a JSON response and ends the request, answering any error itself.
// WriteJSONBody does the same but returns the error: it encodes the response before sending it, so
// an encoding error can still be answered with Abort, and it marks a failed write with
// ErrResponseWrite, which Abort answers by aborting the connection.
package httpserver
