package httpserver_test

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/spacecafe/go-parts/pkg/httpserver"
	"github.com/spacecafe/go-parts/pkg/log"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWriteJSONBody(t *testing.T) {
	t.Parallel()

	rec := httptest.NewRecorder()

	err := httpserver.WriteJSONBody(rec, http.StatusCreated, map[string]string{"name": "a"})
	require.NoError(t, err)
	assert.Equal(t, http.StatusCreated, rec.Code)
	assert.Equal(t, "application/json; charset=utf-8", rec.Header().Get("Content-Type"))
	assert.JSONEq(t, `{"name":"a"}`, rec.Body.String())
}

func TestWriteJSONBody_EncodingErrorLeavesResponseUntouched(t *testing.T) {
	t.Parallel()

	rec := httptest.NewRecorder()

	err := httpserver.WriteJSONBody(rec, http.StatusOK, make(chan int))
	require.ErrorIs(t, err, httpserver.ErrJSONBodyEncoding)
	assert.False(t, rec.Flushed)
	assert.Empty(t, rec.Header().Get("Content-Type"))
	assert.Empty(t, rec.Body.String())

	// The response has not started, so Abort can still send a 500.
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
	httpserver.Abort(rec, req, httpserver.StatusCode(err), err)
	assert.Equal(t, http.StatusInternalServerError, rec.Code)
}

// failingWriter fails every body write, like a client that went away, and records each status.
type failingWriter struct {
	*httptest.ResponseRecorder

	statuses []int
}

func (*failingWriter) Write([]byte) (int, error) {
	return 0, errCause
}

func (w *failingWriter) WriteHeader(code int) {
	w.statuses = append(w.statuses, code)
	w.ResponseRecorder.WriteHeader(code)
}

func TestWriteJSONBody_WriteErrorIsMarked(t *testing.T) {
	t.Parallel()

	err := httpserver.WriteJSONBody(&failingWriter{ResponseRecorder: httptest.NewRecorder()},
		http.StatusOK, map[string]string{"name": "a"})
	require.ErrorIs(t, err, httpserver.ErrResponseWrite)
	require.ErrorIs(t, err, errCause)
}

func TestServeJSON(t *testing.T) {
	t.Parallel()

	rec := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)

	httpserver.ServeJSON(rec, req, http.StatusCreated, map[string]string{"name": "a"})
	assert.Equal(t, http.StatusCreated, rec.Code)
	assert.JSONEq(t, `{"name":"a"}`, rec.Body.String())
}

func TestServeJSON_EncodingError(t *testing.T) {
	t.Parallel()

	rec := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)

	httpserver.ServeJSON(rec, req, http.StatusOK, make(chan int))
	assert.Equal(t, http.StatusInternalServerError, rec.Code)
	assert.Equal(t, "Internal Server Error\n", rec.Body.String())
}

// TestServeJSON_WriteErrorAbortsConnection checks that a failed write aborts the connection and
// sends no second status, with or without a ResponseWriter recording the started response.
func TestServeJSON_WriteErrorAbortsConnection(t *testing.T) {
	t.Parallel()

	tests := map[string]func(*failingWriter, log.Logger) http.ResponseWriter{
		"plain writer": func(writer *failingWriter, _ log.Logger) http.ResponseWriter {
			return writer
		},
		"ResponseWriter": func(writer *failingWriter, logger log.Logger) http.ResponseWriter {
			return &httpserver.ResponseWriter{ResponseWriter: writer, Log: logger}
		},
	}

	for name, wrap := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			var buf bytes.Buffer

			writer := &failingWriter{ResponseRecorder: httptest.NewRecorder()}
			resp := wrap(writer, slog.New(slog.NewTextHandler(&buf, nil)))
			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)

			assert.PanicsWithValue(t, http.ErrAbortHandler, func() {
				httpserver.ServeJSON(resp, req, http.StatusOK, map[string]string{"name": "a"})
			})
			assert.Equal(
				t,
				[]int{http.StatusOK},
				writer.statuses,
				"no second status after the write failed",
			)

			if name == "ResponseWriter" {
				assert.Contains(t, buf.String(), "level=INFO")
				assert.Contains(t, buf.String(), "response write failed")
			}
		})
	}
}
