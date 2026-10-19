package httpserver_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/spacecafe/go-parts/pkg/httpserver"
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
