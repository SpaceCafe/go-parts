package crud_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/spacecafe/go-parts/pkg/httpserver"
	"github.com/spacecafe/go-parts/pkg/httpserver/crud"
	"github.com/stretchr/testify/assert"
)

var (
	// errMockDatabase simulates a database failure. Its message must never reach the client.
	errMockDatabase = errors.New("mock: database is down")

	// errMockBrokenPipe simulates a client that disconnected while the body was written.
	errMockBrokenPipe = errors.New("mock: broken pipe")

	// errMockNameRequired is returned by MockService.Create for an empty name.
	errMockNameRequired = errors.New("mock: name is required")
)

// mockCreatedAt returns the creation time MockRepository assigns, so responses are predictable.
func mockCreatedAt() time.Time {
	return time.Date(2026, 10, 19, 12, 0, 0, 0, time.UTC)
}

// MockSchema is the entity type under test.
type MockSchema struct {
	CreatedAt time.Time `json:"createdAt"`
	Name      string    `json:"name"`
	ID        uint      `json:"id"`
}

// MockRepository is an in-memory Repository. It mirrors DefaultRepository: Update keeps CreatedAt
// and rejects a different ID, and DeleteByID and Update report 0 rows for a missing ID. Handlers
// run concurrently, so every method holds mu.
type MockRepository struct {
	// Err, when set, is returned by every method.
	Err error

	// Entities holds the stored entities by ID.
	Entities map[uint]MockSchema

	mu sync.Mutex

	// Gets counts the calls to GetByID.
	Gets int

	nextID uint
}

func NewMockRepository(entities ...MockSchema) *MockRepository {
	repo := &MockRepository{Entities: make(map[uint]MockSchema)}

	for _, entity := range entities {
		repo.Entities[entity.ID] = entity
		repo.nextID = max(repo.nextID, entity.ID)
	}

	return repo
}

func (r *MockRepository) Create(_ context.Context, entity *MockSchema) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.Err != nil {
		return r.Err
	}

	r.nextID++
	entity.ID = r.nextID
	entity.CreatedAt = mockCreatedAt()
	r.Entities[entity.ID] = *entity

	return nil
}

func (r *MockRepository) DeleteByID(_ context.Context, id uint) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.Err != nil {
		return 0, r.Err
	}

	if _, ok := r.Entities[id]; !ok {
		return 0, nil
	}

	delete(r.Entities, id)

	return 1, nil
}

func (r *MockRepository) GetByID(_ context.Context, id uint) (MockSchema, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.Gets++

	if r.Err != nil {
		return MockSchema{}, r.Err
	}

	entity, ok := r.Entities[id]
	if !ok {
		return MockSchema{}, crud.ErrEntityNotFound
	}

	return entity, nil
}

// List returns nil when empty, like a driver that allocates no slice for zero rows.
func (r *MockRepository) List(_ context.Context) ([]MockSchema, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.Err != nil {
		return nil, r.Err
	}

	var entities []MockSchema
	for _, entity := range r.Entities {
		entities = append(entities, entity)
	}

	slices.SortFunc(entities, func(a, b MockSchema) int { return int(a.ID) - int(b.ID) })

	return entities, nil
}

func (r *MockRepository) Update(_ context.Context, id uint, entity *MockSchema) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.Err != nil {
		return 0, r.Err
	}

	if entity == nil {
		return 0, crud.ErrNilEntity
	}

	if entity.ID != 0 && entity.ID != id {
		return 0, crud.ErrIDMismatch
	}

	entity.ID = id

	stored, ok := r.Entities[id]
	if !ok {
		return 0, nil
	}

	stored.Name = entity.Name
	r.Entities[id] = stored

	return 1, nil
}

// MockService embeds DefaultService and overrides Create to trim the name and reject an empty one.
// Every other method comes from DefaultService, so the tests cover the default behavior.
type MockService struct {
	*crud.DefaultService[MockSchema]
}

func NewMockService(repo crud.Repository[MockSchema]) *MockService {
	return &MockService{DefaultService: crud.NewService(repo)}
}

func (s *MockService) Create(ctx context.Context, entity *MockSchema) error {
	entity.Name = strings.TrimSpace(entity.Name)
	if entity.Name == "" {
		return httpserver.WithStatus(errMockNameRequired, httpserver.ErrUnprocessableEntity)
	}

	return s.DefaultService.Create(ctx, entity)
}

// MockController embeds DefaultController and overrides HandleList to add a header before
// delegating. Every other handler comes from DefaultController.
type MockController struct {
	*crud.DefaultController[MockSchema]
}

func NewMockController(service crud.Service[MockSchema]) *MockController {
	return &MockController{DefaultController: crud.NewController(service)}
}

func (c *MockController) HandleList() http.HandlerFunc {
	next := c.DefaultController.HandleList()

	return func(resp http.ResponseWriter, req *http.Request) {
		resp.Header().Set("X-Mock-Controller", "list")
		next(resp, req)
	}
}

// newHandler mounts the mock stack under /mocks.
func newHandler(repo *MockRepository) http.Handler {
	mux := http.NewServeMux()
	crud.RegisterRoutes(mux, "/mocks", NewMockController(NewMockService(repo)))

	return mux
}

// serve sends a request to handler and returns the recorded response. A non-empty body is sent as
// JSON; headers are given as key/value pairs.
func serve(
	t *testing.T, handler http.Handler, method, path, body string, headers ...string,
) *httptest.ResponseRecorder {
	t.Helper()

	req := httptest.NewRequestWithContext(t.Context(), method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}

	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	return rec
}

func TestCreate(t *testing.T) {
	t.Parallel()

	repo := NewMockRepository()

	rec := serve(t, newHandler(repo), http.MethodPost, "/mocks", `{"name":"  alice  "}`)
	assert.Equal(t, http.StatusCreated, rec.Code)
	assert.JSONEq(
		t,
		`{"id":1,"name":"alice","createdAt":"2026-10-19T12:00:00Z"}`,
		rec.Body.String(),
	)
	assert.Equal(t, "alice", repo.Entities[1].Name)
}

func TestCreate_InvalidBody(t *testing.T) {
	t.Parallel()

	rec := serve(t, newHandler(NewMockRepository()), http.MethodPost, "/mocks", `{"name":`)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
}

func TestCreate_ServiceOverrideRejects(t *testing.T) {
	t.Parallel()

	repo := NewMockRepository()

	rec := serve(t, newHandler(repo), http.MethodPost, "/mocks", `{"name":"   "}`)
	assert.Equal(t, http.StatusUnprocessableEntity, rec.Code)
	assert.Empty(t, repo.Entities)
}

func TestGetByID(t *testing.T) {
	t.Parallel()

	handler := newHandler(
		NewMockRepository(MockSchema{ID: 1, Name: "alice", CreatedAt: mockCreatedAt()}),
	)

	tests := []struct {
		name string
		path string
		body string
		code int
	}{
		{
			"found",
			"/mocks/1",
			`{"id":1,"name":"alice","createdAt":"2026-10-19T12:00:00Z"}`,
			http.StatusOK,
		},
		{"missing", "/mocks/2", "", http.StatusNotFound},
		{"zero ID", "/mocks/0", "", http.StatusNotFound},
		{"non-numeric ID", "/mocks/abc", "", http.StatusNotFound},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			rec := serve(t, handler, http.MethodGet, tt.path, "")
			assert.Equal(t, tt.code, rec.Code)

			if tt.body != "" {
				assert.JSONEq(t, tt.body, rec.Body.String())
			}
		})
	}
}

func TestList(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		body     string
		entities []MockSchema
	}{
		{"empty is an array, not null", `[]`, nil},
		{"sorted entities", `[
			{"id":1,"name":"alice","createdAt":"2026-10-19T12:00:00Z"},
			{"id":2,"name":"bob","createdAt":"2026-10-19T12:00:00Z"}
		]`, []MockSchema{
			{ID: 2, Name: "bob", CreatedAt: mockCreatedAt()},
			{ID: 1, Name: "alice", CreatedAt: mockCreatedAt()},
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			rec := serve(
				t,
				newHandler(NewMockRepository(tt.entities...)),
				http.MethodGet,
				"/mocks",
				"",
			)
			assert.Equal(t, http.StatusOK, rec.Code)
			assert.JSONEq(t, tt.body, rec.Body.String())
			assert.Equal(t, "list", rec.Header().Get("X-Mock-Controller"))
		})
	}
}

func TestUpdate(t *testing.T) {
	t.Parallel()

	repo := NewMockRepository(MockSchema{ID: 1, Name: "old", CreatedAt: mockCreatedAt()})

	// The body tries to change the immutable CreatedAt; the response shows the stored row.
	rec := serve(t, newHandler(repo), http.MethodPut, "/mocks/1",
		`{"id":1,"name":"new","createdAt":"2000-01-01T00:00:00Z"}`)
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.JSONEq(t, `{"id":1,"name":"new","createdAt":"2026-10-19T12:00:00Z"}`, rec.Body.String())
	assert.Empty(t, rec.Header().Get("Preference-Applied"))
	assert.Equal(t, "Prefer", rec.Header().Get("Vary"))
	assert.Equal(t, 1, repo.Gets)
}

func TestUpdate_IDMismatch(t *testing.T) {
	t.Parallel()

	repo := NewMockRepository(MockSchema{ID: 1, Name: "old"})

	rec := serve(t, newHandler(repo), http.MethodPut, "/mocks/1", `{"id":99,"name":"new"}`)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Equal(t, "old", repo.Entities[1].Name)
}

func TestUpdate_PreferMinimal(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		prefer string
	}{
		{"single preference", "return=minimal"},
		{"case and other preferences", "respond-async, Return=Minimal"},
		{"preference with parameters", "return=minimal; foo=bar"},
		{"quoted value", `return="minimal"`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			repo := NewMockRepository(MockSchema{ID: 1, Name: "old", CreatedAt: mockCreatedAt()})

			rec := serve(t, newHandler(repo), http.MethodPut, "/mocks/1", `{"name":"new"}`,
				"Prefer", tt.prefer)
			assert.Equal(t, http.StatusNoContent, rec.Code)
			assert.Empty(t, rec.Body.String())
			assert.Equal(t, "return=minimal", rec.Header().Get("Preference-Applied"))
			assert.Equal(t, "Prefer", rec.Header().Get("Vary"))
			assert.Equal(t, "new", repo.Entities[1].Name)
			assert.Zero(t, repo.Gets, "minimal response must skip the re-read")
		})
	}
}

func TestUpdate_Missing(t *testing.T) {
	t.Parallel()

	rec := serve(t, newHandler(NewMockRepository()), http.MethodPut, "/mocks/1", `{"name":"new"}`)
	assert.Equal(t, http.StatusNotFound, rec.Code)
	assert.Equal(t, "Prefer", rec.Header().Get("Vary"), "error responses vary on Prefer too")
}

func TestDeleteByID(t *testing.T) {
	t.Parallel()

	repo := NewMockRepository(MockSchema{ID: 1, Name: "alice"})
	handler := newHandler(repo)

	rec := serve(t, handler, http.MethodDelete, "/mocks/1", "")
	assert.Equal(t, http.StatusNoContent, rec.Code)
	assert.Empty(t, rec.Body.String())
	assert.Empty(t, repo.Entities)

	rec = serve(t, handler, http.MethodDelete, "/mocks/1", "")
	assert.Equal(t, http.StatusNotFound, rec.Code)
}

func TestRepositoryError_IsHiddenServerError(t *testing.T) {
	t.Parallel()

	tests := []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodPost, "/mocks", `{"name":"alice"}`},
		{http.MethodGet, "/mocks", ""},
		{http.MethodGet, "/mocks/1", ""},
		{http.MethodPut, "/mocks/1", `{"name":"alice"}`},
		{http.MethodDelete, "/mocks/1", ""},
	}

	for _, tt := range tests {
		t.Run(tt.method+" "+tt.path, func(t *testing.T) {
			t.Parallel()

			repo := NewMockRepository(MockSchema{ID: 1})
			repo.Err = errMockDatabase

			rec := serve(t, newHandler(repo), tt.method, tt.path, tt.body)
			assert.Equal(t, http.StatusInternalServerError, rec.Code)
			assert.NotContains(t, rec.Body.String(), errMockDatabase.Error())
		})
	}
}

func TestConstructors_PanicOnNilDependency(t *testing.T) {
	t.Parallel()

	assert.PanicsWithValue(t, "crud: repository must not be nil", func() {
		crud.NewService[MockSchema](nil)
	})
	assert.PanicsWithValue(t, "crud: repository must not be nil", func() {
		crud.NewService[MockSchema]((*MockRepository)(nil))
	})
	assert.PanicsWithValue(t, "crud: service must not be nil", func() {
		crud.NewController[MockSchema](nil)
	})
}

// muxHandler is a router that both registers and serves routes.
type muxHandler interface {
	crud.Mux
	http.Handler
}

func TestRegisterRoutes(t *testing.T) {
	t.Parallel()

	muxes := map[string]func() muxHandler{
		"http.ServeMux":     func() muxHandler { return http.NewServeMux() },
		"httpserver.Router": func() muxHandler { return httpserver.NewRouter() },
	}

	routes := []struct {
		method string
		path   string
		body   string
		prefix string // expected first character of the body, telling item and list apart
		code   int
	}{
		{http.MethodPost, "/mocks", `{"name":"bob"}`, "{", http.StatusCreated},
		{http.MethodGet, "/mocks", "", "[", http.StatusOK},
		{http.MethodGet, "/mocks/1", "", "{", http.StatusOK},
		{http.MethodPut, "/mocks/1", `{"name":"carol"}`, "{", http.StatusOK},
		{http.MethodDelete, "/mocks/1", "", "", http.StatusNoContent},
	}

	for muxName, newMux := range muxes {
		for _, prefix := range []string{"/mocks", "/mocks/", "mocks"} {
			t.Run(muxName+" "+prefix, func(t *testing.T) {
				t.Parallel()

				mux := newMux()
				repo := NewMockRepository(MockSchema{ID: 1, Name: "alice"})
				crud.RegisterRoutes(mux, prefix, NewMockController(NewMockService(repo)))

				for _, route := range routes {
					rec := serve(t, mux, route.method, route.path, route.body)
					assert.Equal(t, route.code, rec.Code, "%s %s", route.method, route.path)
					assert.True(t, strings.HasPrefix(rec.Body.String(), route.prefix),
						"%s %s: body %q", route.method, route.path, rec.Body.String())
				}
			})
		}
	}
}

func TestRegisterRoutes_RootPrefix(t *testing.T) {
	t.Parallel()

	// Every root spelling must register "/{$}"; a bare "/" would catch every path.
	for _, prefix := range []string{"/", "//", ""} {
		t.Run(strconv.Quote(prefix), func(t *testing.T) {
			t.Parallel()

			mux := http.NewServeMux()
			repo := NewMockRepository(MockSchema{ID: 1, Name: "alice"})
			crud.RegisterRoutes(mux, prefix, NewMockController(NewMockService(repo)))

			rec := serve(t, mux, http.MethodGet, "/", "")
			assert.Equal(t, http.StatusOK, rec.Code)
			assert.True(t, strings.HasPrefix(rec.Body.String(), "["))

			rec = serve(t, mux, http.MethodGet, "/1", "")
			assert.Equal(t, http.StatusOK, rec.Code)
			assert.True(t, strings.HasPrefix(rec.Body.String(), "{"))

			rec = serve(t, mux, http.MethodGet, "/unknown/path", "")
			assert.Equal(t, http.StatusNotFound, rec.Code)
		})
	}
}

func TestRegisterRoutes_RepeatedTrailingSlashes(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()
	repo := NewMockRepository(MockSchema{ID: 1, Name: "alice"})
	crud.RegisterRoutes(mux, "/mocks//", NewMockController(NewMockService(repo)))

	rec := serve(t, mux, http.MethodGet, "/mocks", "")
	assert.Equal(t, http.StatusOK, rec.Code)

	rec = serve(t, mux, http.MethodGet, "/mocks/1/extra", "")
	assert.Equal(t, http.StatusNotFound, rec.Code, "the collection route must not match a subtree")
}

// brokenWriter fails every body write, like a client that disconnected mid-response. It records
// each status sent.
type brokenWriter struct {
	*httptest.ResponseRecorder

	statuses []int
}

func (*brokenWriter) Write([]byte) (int, error) {
	return 0, errMockBrokenPipe
}

func (w *brokenWriter) WriteHeader(code int) {
	w.statuses = append(w.statuses, code)
	w.ResponseRecorder.WriteHeader(code)
}

// TestWriteFailure_AbortsConnection checks that a client going away mid-response aborts the
// connection on both muxes, without a second status.
func TestWriteFailure_AbortsConnection(t *testing.T) {
	t.Parallel()

	muxes := map[string]func() muxHandler{
		"http.ServeMux":     func() muxHandler { return http.NewServeMux() },
		"httpserver.Router": func() muxHandler { return httpserver.NewRouter() },
	}

	for name, newMux := range muxes {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			repo := NewMockRepository(MockSchema{ID: 1, Name: "alice"})

			mux := newMux()
			crud.RegisterRoutes(
				mux,
				"/mocks",
				crud.NewController[MockSchema](crud.NewService(repo)),
			)

			writer := &brokenWriter{ResponseRecorder: httptest.NewRecorder()}
			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/mocks/1", nil)

			assert.PanicsWithValue(t, http.ErrAbortHandler, func() { mux.ServeHTTP(writer, req) })
			assert.Equal(
				t,
				[]int{http.StatusOK},
				writer.statuses,
				"no second status after the write failed",
			)
		})
	}
}

// unencodableSchema cannot be encoded as JSON, because encoding/json rejects channels.
type unencodableSchema struct {
	Channel chan int
}

// unencodableRepository returns an unencodableSchema for every ID.
type unencodableRepository struct{}

func (unencodableRepository) Create(context.Context, *unencodableSchema) error { return nil }

func (unencodableRepository) DeleteByID(context.Context, uint) (int, error) { return 1, nil }

func (unencodableRepository) GetByID(context.Context, uint) (unencodableSchema, error) {
	return unencodableSchema{Channel: make(chan int)}, nil
}

func (unencodableRepository) List(context.Context) ([]unencodableSchema, error) { return nil, nil }

func (unencodableRepository) Update(context.Context, uint, *unencodableSchema) (int, error) {
	return 1, nil
}

func TestEncodingFailure_Aborts(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()
	crud.RegisterRoutes(mux, "/mocks",
		crud.NewController(crud.NewService[unencodableSchema](unencodableRepository{})))

	rec := serve(t, mux, http.MethodGet, "/mocks/1", "")
	assert.Equal(t, http.StatusInternalServerError, rec.Code)
}
