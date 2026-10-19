package crudgorm_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/spacecafe/go-parts/pkg/httpserver"
	"github.com/spacecafe/go-parts/pkg/httpserver/crud"
	"github.com/spacecafe/go-parts/pkg/httpserver/crud/crudgorm"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// MockSchema is the entity type under test. ID and CreatedAt are read-only for gorm, so the
// database generates both and client values are ignored. Email checks mutable and immutable fields.
type MockSchema struct {
	CreatedAt time.Time `gorm:"->;default:CURRENT_TIMESTAMP" json:"createdAt"`

	Name  string `json:"name"`
	Email string `json:"email,omitempty"`

	ID uint `gorm:"primaryKey;->" json:"id"`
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

// newGormDB returns a migrated in-memory SQLite database. Every connection to ":memory:" opens a
// separate database, so the pool is limited to one connection.
func newGormDB(t *testing.T) *gorm.DB {
	t.Helper()

	gormDB, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	require.NoError(t, err)

	sqlDB, err := gormDB.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })

	require.NoError(t, gormDB.AutoMigrate(&MockSchema{}))

	return gormDB
}

// seed stores entity through gorm directly and returns it with its generated ID and CreatedAt.
func seed(t *testing.T, gormDB *gorm.DB, entity MockSchema) MockSchema {
	t.Helper()

	require.NoError(t, gormDB.Create(&entity).Error)

	return entity
}

func TestRepository_Create(t *testing.T) {
	t.Parallel()

	gormDB := newGormDB(t)
	repo := crudgorm.NewRepository[MockSchema](gormDB)

	// The read-only tags on MockSchema make the database ignore the client's ID and CreatedAt.
	entity := MockSchema{
		ID:        50,
		Name:      "alice",
		CreatedAt: time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC),
	}

	require.NoError(t, repo.Create(t.Context(), &entity))
	assert.Equal(t, uint(1), entity.ID)
	assert.WithinDuration(t, time.Now(), entity.CreatedAt, time.Minute)

	stored, err := repo.GetByID(t.Context(), entity.ID)
	require.NoError(t, err)
	assert.True(t, entity.CreatedAt.Equal(stored.CreatedAt),
		"returned %v, stored %v", entity.CreatedAt, stored.CreatedAt)
}

func TestRepository_GetByID(t *testing.T) {
	t.Parallel()

	gormDB := newGormDB(t)
	repo := crudgorm.NewRepository[MockSchema](gormDB)
	stored := seed(t, gormDB, MockSchema{Name: "alice"})

	entity, err := repo.GetByID(t.Context(), stored.ID)
	require.NoError(t, err)
	assert.Equal(t, "alice", entity.Name)

	_, err = repo.GetByID(t.Context(), 99)
	require.ErrorIs(t, err, crud.ErrEntityNotFound)
	assert.Equal(t, http.StatusNotFound, httpserver.StatusCode(err))
}

func TestRepository_List(t *testing.T) {
	t.Parallel()

	gormDB := newGormDB(t)
	repo := crudgorm.NewRepository[MockSchema](gormDB)

	entities, err := repo.List(t.Context())
	require.NoError(t, err)
	assert.Empty(t, entities)

	seed(t, gormDB, MockSchema{Name: "alice"})
	seed(t, gormDB, MockSchema{Name: "bob"})

	entities, err = repo.List(t.Context())
	require.NoError(t, err)
	assert.Len(t, entities, 2)
}

func TestRepository_DeleteByID(t *testing.T) {
	t.Parallel()

	gormDB := newGormDB(t)
	repo := crudgorm.NewRepository[MockSchema](gormDB)
	stored := seed(t, gormDB, MockSchema{Name: "alice"})

	rows, err := repo.DeleteByID(t.Context(), stored.ID)
	require.NoError(t, err)
	assert.Equal(t, 1, rows)

	rows, err = repo.DeleteByID(t.Context(), stored.ID)
	require.NoError(t, err)
	assert.Zero(t, rows)
}

func TestRepository_Update(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		wantName  string
		wantEmail string
		opts      []crudgorm.Option
	}{
		{"all fields by default", "new", "new@example.com", nil},
		{"immutable field is kept", "new", "old@example.com", []crudgorm.Option{
			crudgorm.WithImmutableFields("email"),
		}},
		{"only mutable fields are written", "new", "old@example.com", []crudgorm.Option{
			crudgorm.WithMutableFields("name"),
		}},
		{"several mutable fields", "new", "new@example.com", []crudgorm.Option{
			crudgorm.WithMutableFields("name", "email"),
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			gormDB := newGormDB(t)
			repo := crudgorm.NewRepository[MockSchema](gormDB, tt.opts...)
			stored := seed(t, gormDB, MockSchema{Name: "old", Email: "old@example.com"})

			// CreatedAt is always immutable, so this value must not be written.
			update := MockSchema{
				ID:        stored.ID,
				Name:      "new",
				Email:     "new@example.com",
				CreatedAt: time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC),
			}

			rows, err := repo.Update(t.Context(), stored.ID, &update)
			require.NoError(t, err)
			assert.Equal(t, 1, rows)

			got, err := repo.GetByID(t.Context(), stored.ID)
			require.NoError(t, err)
			assert.Equal(t, stored.ID, got.ID)
			assert.Equal(t, tt.wantName, got.Name)
			assert.Equal(t, tt.wantEmail, got.Email)
			assert.True(t, stored.CreatedAt.Equal(got.CreatedAt),
				"created_at changed: %v → %v", stored.CreatedAt, got.CreatedAt)
		})
	}
}

func TestRepository_UpdateID(t *testing.T) {
	t.Parallel()

	gormDB := newGormDB(t)
	repo := crudgorm.NewRepository[MockSchema](gormDB)
	stored := seed(t, gormDB, MockSchema{Name: "old"})

	update := MockSchema{Name: "no ID"}

	rows, err := repo.Update(t.Context(), stored.ID, &update)
	require.NoError(t, err)
	assert.Equal(t, 1, rows)
	assert.Equal(t, stored.ID, update.ID, "Update must set the ID on the entity")

	rows, err = repo.Update(t.Context(), stored.ID, &MockSchema{ID: 99, Name: "other ID"})
	require.ErrorIs(t, err, crud.ErrIDMismatch)
	assert.Equal(t, http.StatusBadRequest, httpserver.StatusCode(err))
	assert.Zero(t, rows)

	got, err := repo.GetByID(t.Context(), stored.ID)
	require.NoError(t, err)
	assert.Equal(t, "no ID", got.Name)
}

func TestRepository_UpdateMissingOrNil(t *testing.T) {
	t.Parallel()

	repo := crudgorm.NewRepository[MockSchema](newGormDB(t))

	rows, err := repo.Update(t.Context(), 99, &MockSchema{Name: "new"})
	require.NoError(t, err)
	assert.Zero(t, rows)

	_, err = repo.Update(t.Context(), 1, nil)
	require.ErrorIs(t, err, crud.ErrNilEntity)
}

func TestRepository_UpdateWritesZeroValues(t *testing.T) {
	t.Parallel()

	gormDB := newGormDB(t)
	repo := crudgorm.NewRepository[MockSchema](gormDB)
	stored := seed(t, gormDB, MockSchema{Name: "old", Email: "old@example.com"})

	rows, err := repo.Update(t.Context(), stored.ID, &MockSchema{Name: "new"})
	require.NoError(t, err)
	assert.Equal(t, 1, rows)

	got, err := repo.GetByID(t.Context(), stored.ID)
	require.NoError(t, err)
	assert.Empty(t, got.Email, "an update replaces the entity, so an omitted field is cleared")
}

// MockHookedSchema has a pointer-receiver BeforeUpdate hook in the style of the gorm docs.
type MockHookedSchema struct {
	Name  string
	Email string
	ID    uint `gorm:"primaryKey;->"`
}

// BeforeUpdate overrides Email through the statement, as the gorm docs recommend.
func (*MockHookedSchema) BeforeUpdate(tx *gorm.DB) error {
	tx.Statement.SetColumn("Email", "hooked@example.com")

	return nil
}

func TestRepository_UpdateRunsHooks(t *testing.T) {
	t.Parallel()

	gormDB := newGormDB(t)
	require.NoError(t, gormDB.AutoMigrate(&MockHookedSchema{}))

	repo := crudgorm.NewRepository[MockHookedSchema](gormDB)
	stored := MockHookedSchema{Name: "old", Email: "old@example.com"}
	require.NoError(t, repo.Create(t.Context(), &stored))

	rows, err := repo.Update(t.Context(), stored.ID, &MockHookedSchema{Name: "new"})
	require.NoError(t, err)
	assert.Equal(t, 1, rows)

	got, err := repo.GetByID(t.Context(), stored.ID)
	require.NoError(t, err)
	assert.Equal(t, "new", got.Name)
	assert.Equal(t, "hooked@example.com", got.Email)
}

func TestRepository_CreateNil(t *testing.T) {
	t.Parallel()

	repo := crudgorm.NewRepository[MockSchema](newGormDB(t))
	require.ErrorIs(t, repo.Create(t.Context(), nil), crud.ErrNilEntity)
}

// MockPointerKeySchema has a pointer primary key, which the ID check must dereference.
type MockPointerKeySchema struct {
	ID   *uint `gorm:"primaryKey"`
	Name string
}

func TestRepository_UpdatePointerKey(t *testing.T) {
	t.Parallel()

	gormDB := newGormDB(t)
	require.NoError(t, gormDB.AutoMigrate(&MockPointerKeySchema{}))

	repo := crudgorm.NewRepository[MockPointerKeySchema](gormDB)
	stored := MockPointerKeySchema{Name: "old"}
	require.NoError(t, repo.Create(t.Context(), &stored))
	require.NotNil(t, stored.ID)

	id := *stored.ID
	other := id + 1

	rows, err := repo.Update(t.Context(), id, &MockPointerKeySchema{ID: &id, Name: "same ID"})
	require.NoError(t, err)
	assert.Equal(t, 1, rows)

	_, err = repo.Update(t.Context(), id, &MockPointerKeySchema{ID: &other, Name: "other ID"})
	require.ErrorIs(t, err, crud.ErrIDMismatch)

	update := MockPointerKeySchema{Name: "no ID"}
	rows, err = repo.Update(t.Context(), id, &update)
	require.NoError(t, err)
	assert.Equal(t, 1, rows)
	require.NotNil(t, update.ID)
	assert.Equal(t, id, *update.ID)
}

// MockGormModelSchema embeds gorm.Model, whose DeletedAt has a JSON name.
type MockGormModelSchema struct {
	gorm.Model

	Name string
}

func TestRepository_UpdateNeverWritesDeletedAt(t *testing.T) {
	t.Parallel()

	gormDB := newGormDB(t)
	require.NoError(t, gormDB.AutoMigrate(&MockGormModelSchema{}))

	repo := crudgorm.NewRepository[MockGormModelSchema](gormDB)
	stored := MockGormModelSchema{Name: "old"}
	require.NoError(t, repo.Create(t.Context(), &stored))

	update := MockGormModelSchema{
		DeletedAt: gorm.DeletedAt{Time: time.Now(), Valid: true},
		Name:      "new",
	}

	rows, err := repo.Update(t.Context(), stored.ID, &update)
	require.NoError(t, err)
	assert.Equal(t, 1, rows)

	got, err := repo.GetByID(t.Context(), stored.ID)
	require.NoError(t, err, "an update must not soft-delete the row")
	assert.Equal(t, "new", got.Name)
}

// MockUniqueSchema has a unique column to provoke constraint violations.
type MockUniqueSchema struct {
	Email string `gorm:"uniqueIndex" json:"email"`
	ID    uint   `gorm:"primaryKey"  json:"id"`
}

func TestRepository_ConstraintViolations(t *testing.T) {
	t.Parallel()

	gormDB := newGormDB(t)
	require.NoError(t, gormDB.AutoMigrate(&MockUniqueSchema{}))

	repo := crudgorm.NewRepository[MockUniqueSchema](gormDB)
	require.NoError(t, repo.Create(t.Context(), &MockUniqueSchema{Email: "a@example.com"}))

	other := MockUniqueSchema{Email: "b@example.com"}
	require.NoError(t, repo.Create(t.Context(), &other))

	_, updateErr := repo.Update(t.Context(), other.ID, &MockUniqueSchema{Email: "a@example.com"})

	tests := map[string]error{
		"duplicate unique column": repo.Create(
			t.Context(),
			&MockUniqueSchema{Email: "a@example.com"},
		),
		"duplicate primary key": repo.Create(
			t.Context(),
			&MockUniqueSchema{ID: 1, Email: "c@example.com"},
		),
		"update to taken value": updateErr,
	}

	for name, err := range tests {
		require.ErrorIs(t, err, gorm.ErrDuplicatedKey, name)
		assert.Equal(t, http.StatusConflict, httpserver.StatusCode(err), name)
	}

	// Over HTTP, the client sees 409 with gorm's generic message, not the driver's table details.
	mux := http.NewServeMux()
	crud.RegisterRoutes(mux, "/uniques", crud.NewController(crud.NewService(repo)))

	rec := serve(t, mux, http.MethodPost, "/uniques", `{"email":"a@example.com"}`)
	assert.Equal(t, http.StatusConflict, rec.Code)
	assert.NotContains(t, rec.Body.String(), "mock_unique_schemas")
}

// MockParentSchema and MockChildSchema are linked by a foreign key.
type MockParentSchema struct {
	ID uint `gorm:"primaryKey"`
}

type MockChildSchema struct {
	Parent   *MockParentSchema
	ParentID uint
	ID       uint `gorm:"primaryKey"`
}

func TestRepository_ForeignKeyViolations(t *testing.T) {
	t.Parallel()

	gormDB := newGormDB(t)
	require.NoError(t, gormDB.Exec("PRAGMA foreign_keys = ON").Error)
	require.NoError(t, gormDB.AutoMigrate(&MockParentSchema{}, &MockChildSchema{}))

	parents := crudgorm.NewRepository[MockParentSchema](gormDB)
	children := crudgorm.NewRepository[MockChildSchema](gormDB)

	parent := MockParentSchema{}
	require.NoError(t, parents.Create(t.Context(), &parent))
	require.NoError(t, children.Create(t.Context(), &MockChildSchema{ParentID: parent.ID}))

	// Create and Update reference a missing parent: the body is invalid (422).
	err := children.Create(t.Context(), &MockChildSchema{ParentID: 99})
	require.ErrorIs(t, err, gorm.ErrForeignKeyViolated, "create a child of a missing parent")
	assert.Equal(t, http.StatusUnprocessableEntity, httpserver.StatusCode(err))

	_, err = children.Update(t.Context(), 1, &MockChildSchema{ParentID: 99})
	require.ErrorIs(t, err, gorm.ErrForeignKeyViolated, "move a child to a missing parent")
	assert.Equal(t, http.StatusUnprocessableEntity, httpserver.StatusCode(err))

	// Delete of a referenced parent conflicts with existing rows (409).

	_, err = parents.DeleteByID(t.Context(), parent.ID)
	require.ErrorIs(t, err, gorm.ErrForeignKeyViolated, "parent with children")
	assert.Equal(t, http.StatusConflict, httpserver.StatusCode(err))
}

// MockCustomKeySchema has a primary key column that is not named "id".
type MockCustomKeySchema struct {
	Name string `json:"name"`

	UserID uint `gorm:"primaryKey;->" json:"userID"`
}

func TestRepository_CustomPrimaryKey(t *testing.T) {
	t.Parallel()

	gormDB := newGormDB(t)
	require.NoError(t, gormDB.AutoMigrate(&MockCustomKeySchema{}))

	mux := http.NewServeMux()
	repo := crudgorm.NewRepository[MockCustomKeySchema](gormDB)
	crud.RegisterRoutes(mux, "/users", crud.NewController(crud.NewService(repo)))

	rec := serve(t, mux, http.MethodPost, "/users", `{"name":"alice"}`)
	require.Equal(t, http.StatusCreated, rec.Code)
	assert.JSONEq(t, `{"userID":1,"name":"alice"}`, rec.Body.String())

	rec = serve(t, mux, http.MethodGet, "/users/1", "")
	assert.Equal(t, http.StatusOK, rec.Code)

	rec = serve(t, mux, http.MethodPut, "/users/1", `{"userID":1,"name":"bob"}`)
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.JSONEq(t, `{"userID":1,"name":"bob"}`, rec.Body.String())

	rec = serve(t, mux, http.MethodPut, "/users/1", `{"userID":99,"name":"carol"}`)
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	rec = serve(t, mux, http.MethodDelete, "/users/1", "")
	assert.Equal(t, http.StatusNoContent, rec.Code)

	rec = serve(t, mux, http.MethodGet, "/users/1", "")
	assert.Equal(t, http.StatusNotFound, rec.Code)
}

// MockOwnerSchema has an association that clients must not be able to write through the body.
type MockOwnerSchema struct {
	Name  string
	Items []MockItemSchema `gorm:"foreignKey:OwnerID"`
	ID    uint             `gorm:"primaryKey;->"`
}

// MockItemSchema belongs to a MockOwnerSchema.
type MockItemSchema struct {
	Secret  string
	ID      uint `gorm:"primaryKey"`
	OwnerID uint
}

func TestRepository_IgnoresAssociations(t *testing.T) {
	t.Parallel()

	gormDB := newGormDB(t)
	require.NoError(t, gormDB.AutoMigrate(&MockOwnerSchema{}, &MockItemSchema{}))

	repo := crudgorm.NewRepository[MockOwnerSchema](gormDB)

	victim := MockOwnerSchema{Name: "victim"}
	require.NoError(t, repo.Create(t.Context(), &victim))
	require.NoError(t, gormDB.Create(&MockItemSchema{Secret: "victim's", OwnerID: victim.ID}).Error)

	attacker := MockOwnerSchema{Name: "attacker", Items: []MockItemSchema{{Secret: "injected"}}}
	require.NoError(t, repo.Create(t.Context(), &attacker))

	// Update tries to insert a new item and to take over the victim's item 1.
	_, err := repo.Update(t.Context(), attacker.ID, &MockOwnerSchema{
		Name:  "attacker",
		Items: []MockItemSchema{{Secret: "injected"}, {ID: 1, Secret: "stolen"}},
	})
	require.NoError(t, err)

	var items []MockItemSchema
	require.NoError(t, gormDB.Find(&items).Error)
	require.Len(t, items, 1, "neither Create nor Update may insert associated rows")
	assert.Equal(t, victim.ID, items[0].OwnerID, "Update must not reassign another owner's row")
	assert.Equal(t, "victim's", items[0].Secret)
}

// MockReloadSchema records whether gorm loaded it from the database.
type MockReloadSchema struct {
	Name   string
	Loaded bool `gorm:"-"`
	ID     uint `gorm:"primaryKey;->"`
}

// AfterFind runs when gorm reads the row, so Loaded proves that Create read it back.
func (m *MockReloadSchema) AfterFind(*gorm.DB) error {
	m.Loaded = true

	return nil
}

func TestRepository_CreateReadsBack(t *testing.T) {
	t.Parallel()

	gormDB := newGormDB(t)
	require.NoError(t, gormDB.AutoMigrate(&MockReloadSchema{}))

	entity := MockReloadSchema{Name: "alice"}
	require.NoError(
		t,
		crudgorm.NewRepository[MockReloadSchema](gormDB).Create(t.Context(), &entity),
	)
	assert.True(t, entity.Loaded, "Create must read the stored row back")
	assert.Equal(t, uint(1), entity.ID)
}

func TestOptions_AppendAndCopy(t *testing.T) {
	t.Parallel()

	immutable := []string{"email"}
	repo := crudgorm.NewRepository[MockSchema](newGormDB(t),
		crudgorm.WithImmutableFields(immutable...),
		crudgorm.WithImmutableFields("created_at"),
		crudgorm.WithMutableFields("name"),
		crudgorm.WithMutableFields("email"),
	)

	immutable[0] = "changed"

	assert.Equal(t, []string{"email", "created_at"}, repo.ImmutableFields())
	assert.Equal(t, []string{"name", "email"}, repo.MutableFields())

	// The getters return copies, so a caller cannot change the repository's settings.
	repo.ImmutableFields()[0] = "changed"
	repo.MutableFields()[0] = "changed"
	assert.Equal(t, []string{"email", "created_at"}, repo.ImmutableFields())
	assert.Equal(t, []string{"name", "email"}, repo.MutableFields())
}

// MockNoKeySchema has no primary key, so lookups by ID cannot work.
type MockNoKeySchema struct {
	Name    string
	OwnerID uint
}

func TestNewRepository_PanicsWithoutPrimaryKey(t *testing.T) {
	t.Parallel()

	assert.PanicsWithValue(t, "crudgorm: entity type MockNoKeySchema has no primary key", func() {
		crudgorm.NewRepository[MockNoKeySchema](newGormDB(t))
	})
}

func TestRepository_CreateIgnoresDeletedAt(t *testing.T) {
	t.Parallel()

	gormDB := newGormDB(t)
	require.NoError(t, gormDB.AutoMigrate(&MockGormModelSchema{}))

	repo := crudgorm.NewRepository[MockGormModelSchema](gormDB)
	entity := MockGormModelSchema{
		DeletedAt: gorm.DeletedAt{Time: time.Now(), Valid: true},
		Name:      "alice",
	}

	require.NoError(
		t,
		repo.Create(t.Context(), &entity),
		"a forged deletedAt must not break Create",
	)
	assert.False(t, entity.DeletedAt.Valid)

	_, err := repo.GetByID(t.Context(), entity.ID)
	require.NoError(t, err, "a forged deletedAt must not create a soft-deleted row")
}

// MockCompositeKeySchema has a composite primary key, which a single ID cannot address.
type MockCompositeKeySchema struct {
	ID       uint `gorm:"primaryKey"`
	TenantID uint `gorm:"primaryKey"`
}

func TestNewRepository_PanicsOnCompositeKey(t *testing.T) {
	t.Parallel()

	assert.PanicsWithValue(
		t,
		"crudgorm: entity type MockCompositeKeySchema has a composite primary key",
		func() { crudgorm.NewRepository[MockCompositeKeySchema](newGormDB(t)) },
	)
}

func TestRepository_DB(t *testing.T) {
	t.Parallel()

	gormDB := newGormDB(t)
	assert.Same(t, gormDB, crudgorm.NewRepository[MockSchema](gormDB).DB())
}

// MockCustomTimestampsSchema names its creation and soft-delete columns differently, so they must
// be recognized by role, not by name.
type MockCustomTimestampsSchema struct {
	Born      time.Time `gorm:"autoCreateTime"`
	RemovedAt gorm.DeletedAt
	Name      string
	ID        uint `gorm:"primaryKey;->"`
}

func TestRepository_ProtectsGeneratedColumnsByRole(t *testing.T) {
	t.Parallel()

	gormDB := newGormDB(t)
	require.NoError(t, gormDB.AutoMigrate(&MockCustomTimestampsSchema{}))

	repo := crudgorm.NewRepository[MockCustomTimestampsSchema](gormDB)
	forged := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)

	created := MockCustomTimestampsSchema{
		Name:      "old",
		RemovedAt: gorm.DeletedAt{Time: forged, Valid: true},
	}
	require.NoError(t, repo.Create(t.Context(), &created))
	assert.False(t, created.RemovedAt.Valid, "create must not write the soft-delete column")

	_, err := repo.Update(t.Context(), created.ID, &MockCustomTimestampsSchema{
		Born:      forged,
		RemovedAt: gorm.DeletedAt{Time: forged, Valid: true},
		Name:      "new",
	})
	require.NoError(t, err)

	got, err := repo.GetByID(t.Context(), created.ID)
	require.NoError(t, err, "update must not write the soft-delete column")
	assert.Equal(t, "new", got.Name)
	assert.True(t, created.Born.Equal(got.Born), "update must not write the creation timestamp")
}

// MockOrderID is a key type with its own String method, which must not affect the ID check.
type MockOrderID uint

func (MockOrderID) String() string {
	return "order"
}

// MockNamedKeySchema uses MockOrderID as its primary key.
type MockNamedKeySchema struct {
	Name string
	ID   MockOrderID `gorm:"primaryKey"`
}

func TestRepository_UpdateNamedKeyType(t *testing.T) {
	t.Parallel()

	gormDB := newGormDB(t)
	require.NoError(t, gormDB.AutoMigrate(&MockNamedKeySchema{}))

	repo := crudgorm.NewRepository[MockNamedKeySchema](gormDB)
	stored := MockNamedKeySchema{Name: "old"}
	require.NoError(t, repo.Create(t.Context(), &stored))

	rows, err := repo.Update(
		t.Context(),
		uint(stored.ID),
		&MockNamedKeySchema{ID: stored.ID, Name: "new"},
	)
	require.NoError(t, err)
	assert.Equal(t, 1, rows)

	_, err = repo.Update(
		t.Context(),
		uint(stored.ID),
		&MockNamedKeySchema{ID: stored.ID + 1, Name: "x"},
	)
	require.ErrorIs(t, err, crud.ErrIDMismatch)
}

// insertSnapshots records, per entity name, the values MockReadOnlyKeySchema held when gorm
// inserted it.
var insertSnapshots sync.Map //nolint:gochecknoglobals // Hooks cannot reach test-local state.

// MockReadOnlyKeySchema has a read-only key and creation time, as crudgorm.Model does.
type MockReadOnlyKeySchema struct {
	CreatedAt time.Time `gorm:"->;default:CURRENT_TIMESTAMP"`

	Name string

	ID uint `gorm:"primaryKey;->"`
}

// BeforeCreate records the values that reach the insert.
func (m *MockReadOnlyKeySchema) BeforeCreate(*gorm.DB) error {
	insertSnapshots.Store(m.Name, *m)

	return nil
}

// TestRepository_CreateClearsReadOnlyFields checks that read-only fields reach the insert as zero.
// Without RETURNING (MySQL, MariaDB), gorm fills the key from the insert ID only when it is zero,
// so a client-sent ID would otherwise make the read-back return another row.
func TestRepository_CreateClearsReadOnlyFields(t *testing.T) {
	t.Parallel()

	gormDB := newGormDB(t)
	require.NoError(t, gormDB.AutoMigrate(&MockReadOnlyKeySchema{}))

	entity := MockReadOnlyKeySchema{
		CreatedAt: time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC),
		Name:      t.Name(),
		ID:        50,
	}
	require.NoError(
		t,
		crudgorm.NewRepository[MockReadOnlyKeySchema](gormDB).Create(t.Context(), &entity),
	)

	snapshot, ok := insertSnapshots.Load(t.Name())
	require.True(t, ok)

	inserted, ok := snapshot.(MockReadOnlyKeySchema)
	require.True(t, ok)
	assert.Zero(t, inserted.ID, "the key must be zero when gorm inserts")
	assert.True(t, inserted.CreatedAt.IsZero(), "read-only fields must be zero when gorm inserts")
	assert.Equal(t, uint(1), entity.ID)
}

func TestNewRepository_ValidatesFieldOptions(t *testing.T) {
	t.Parallel()

	gormDB := newGormDB(t)

	panics := map[string]struct {
		want string
		opts []crudgorm.Option
	}{
		"unknown immutable field": {
			want: `crudgorm: entity type MockSchema has no field "nickname"`,
			opts: []crudgorm.Option{crudgorm.WithImmutableFields("nickname")},
		},
		"unknown mutable field": {
			want: `crudgorm: entity type MockSchema has no field "nickname"`,
			opts: []crudgorm.Option{crudgorm.WithMutableFields("nickname")},
		},
		"mutable field is the primary key": {
			want: "crudgorm: entity type MockSchema has no writable mutable field",
			opts: []crudgorm.Option{crudgorm.WithMutableFields("id")},
		},
		"mutable field is also immutable": {
			want: "crudgorm: entity type MockSchema has no writable mutable field",
			opts: []crudgorm.Option{
				crudgorm.WithMutableFields("Name"), crudgorm.WithImmutableFields("name"),
			},
		},
	}

	for name, tt := range panics {
		assert.PanicsWithValue(t, tt.want, func() {
			crudgorm.NewRepository[MockSchema](gormDB, tt.opts...)
		}, name)
	}

	// Go field names and column names are both valid, as in gorm's Select and Omit.
	assert.NotPanics(t, func() {
		crudgorm.NewRepository[MockSchema](gormDB,
			crudgorm.WithMutableFields("Name", "email"), crudgorm.WithImmutableFields("Email"))
	})
}

func TestNewRepository_PanicsOnNilDatabase(t *testing.T) {
	t.Parallel()

	assert.PanicsWithValue(t, "crudgorm: database must not be nil", func() {
		crudgorm.NewRepository[MockSchema](nil)
	})
}

// TestDefaultStack runs every route through the default controller, service and repository.
func TestDefaultStack(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()
	repo := crudgorm.NewRepository[MockSchema](newGormDB(t))
	crud.RegisterRoutes(mux, "/mocks", crud.NewController(crud.NewService(repo)))

	rec := serve(t, mux, http.MethodGet, "/mocks", "")
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.JSONEq(t, `[]`, rec.Body.String())

	rec = serve(t, mux, http.MethodPost, "/mocks", `{"name":"alice"}`)
	require.Equal(t, http.StatusCreated, rec.Code)
	assert.Contains(t, rec.Body.String(), `"id":1`)

	rec = serve(t, mux, http.MethodPut, "/mocks/1", `{"id":99,"name":"bob"}`)
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	rec = serve(t, mux, http.MethodPut, "/mocks/1", `{"id":1,"name":"bob"}`)
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"id":1`)
	assert.Contains(t, rec.Body.String(), `"name":"bob"`)

	rec = serve(t, mux, http.MethodPut, "/mocks/1", `{"name":"carol"}`, "Prefer", "return=minimal")
	assert.Equal(t, http.StatusNoContent, rec.Code)

	rec = serve(t, mux, http.MethodGet, "/mocks/1", "")
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"name":"carol"`)

	rec = serve(t, mux, http.MethodPut, "/mocks/2", `{"name":"dave"}`)
	assert.Equal(t, http.StatusNotFound, rec.Code)

	rec = serve(t, mux, http.MethodDelete, "/mocks/1", "")
	assert.Equal(t, http.StatusNoContent, rec.Code)

	rec = serve(t, mux, http.MethodGet, "/mocks/1", "")
	assert.Equal(t, http.StatusNotFound, rec.Code)
}

// MockModelSchema embeds crudgorm.Model to test its field protection and soft deletes.
//
//nolint:govet // fieldalignment wants Name first, but embedded fields come first for readability.
type MockModelSchema struct {
	crudgorm.Model

	Name string `json:"name"`
}

// mockModelResponse decodes a MockModelSchema response.
type mockModelResponse struct {
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
	Name      string    `json:"name"`
	ID        uint      `json:"id"`
}

func decodeModel(t *testing.T, body string) mockModelResponse {
	t.Helper()

	var resp mockModelResponse
	require.NoError(t, json.Unmarshal([]byte(body), &resp))
	assert.NotContains(t, body, "eletedAt", "the soft-delete timestamp must not appear in JSON")

	return resp
}

// TestModel runs crudgorm.Model through the default stack. Every generated field in a request body
// must be ignored.
func TestModel(t *testing.T) {
	t.Parallel()

	gormDB := newGormDB(t)
	require.NoError(t, gormDB.AutoMigrate(&MockModelSchema{}))

	mux := http.NewServeMux()
	repo := crudgorm.NewRepository[MockModelSchema](gormDB)
	crud.RegisterRoutes(mux, "/models", crud.NewController(crud.NewService(repo)))

	const forged = `"createdAt":"2000-01-01T00:00:00Z","updatedAt":"2000-01-01T00:00:00Z"`

	// DeletedAt has no JSON name, so the strict body decoder rejects it as an unknown field.
	for _, field := range []string{"deletedAt", "DeletedAt"} {
		rec := serve(
			t,
			mux,
			http.MethodPost,
			"/models",
			`{"name":"alice","`+field+`":"2000-01-01T00:00:00Z"}`,
		)
		assert.Equal(t, http.StatusBadRequest, rec.Code, field)
	}

	rec := serve(t, mux, http.MethodPost, "/models", `{"name":"alice","id":50,`+forged+`}`)
	require.Equal(t, http.StatusCreated, rec.Code)

	created := decodeModel(t, rec.Body.String())
	assert.Equal(t, uint(1), created.ID)
	assert.WithinDuration(t, time.Now(), created.CreatedAt, time.Minute)
	assert.WithinDuration(t, time.Now(), created.UpdatedAt, time.Minute)

	rec = serve(t, mux, http.MethodPut, "/models/1", `{"name":"bob",`+forged+`}`)
	require.Equal(t, http.StatusOK, rec.Code)

	updated := decodeModel(t, rec.Body.String())
	assert.Equal(t, "bob", updated.Name)
	assert.True(t, created.CreatedAt.Equal(updated.CreatedAt), "createdAt changed on update")
	assert.True(t, updated.UpdatedAt.After(created.CreatedAt), "updatedAt not refreshed on update")

	rec = serve(t, mux, http.MethodDelete, "/models/1", "")
	assert.Equal(t, http.StatusNoContent, rec.Code)

	for _, req := range [][2]string{
		{http.MethodGet, "/models/1"},
		{http.MethodPut, "/models/1"},
		{http.MethodDelete, "/models/1"},
	} {
		rec = serve(t, mux, req[0], req[1], `{"name":"carol"}`)
		assert.Equal(t, http.StatusNotFound, rec.Code, "%s after soft delete", req[0])
	}

	rec = serve(t, mux, http.MethodGet, "/models", "")
	assert.JSONEq(t, `[]`, rec.Body.String())
}
