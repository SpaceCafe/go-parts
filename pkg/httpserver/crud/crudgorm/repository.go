package crudgorm

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"

	"github.com/spacecafe/go-parts/pkg/httpserver"
	"github.com/spacecafe/go-parts/pkg/httpserver/crud"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/schema"
)

var _ crud.Repository[any] = (*Repository[any])(nil)

// Repository implements crud.Repository with gorm. Create it with NewRepository, which resolves
// the primary key and the generated columns of T. Types that embed Repository reach its settings
// through DB, ImmutableFields and MutableFields.
type Repository[T any] struct {
	db         *gorm.DB
	primaryKey *schema.Field

	// createOmitted and updateOmitted are the columns Create and Update never write. createZeroed
	// are the fields Create clears before the insert, because the insert does not store them.
	createOmitted []string
	updateOmitted []string
	createZeroed  []*schema.Field

	immutableFields []string
	mutableFields   []string
}

// NewRepository returns a Repository that uses database. It panics if database is nil, or if T has
// no primary key or a composite one, because lookups by a single ID would match the wrong rows.
func NewRepository[T any](database *gorm.DB, opts ...Option) *Repository[T] {
	if database == nil {
		panic("crudgorm: database must not be nil")
	}

	stmt := &gorm.Statement{DB: database}
	if err := stmt.Parse(new(T)); err != nil { //nolint:noinlineerr // Scoped to the panic.
		panic(fmt.Sprintf("crudgorm: cannot parse entity type: %v", err))
	}

	switch {
	case stmt.Schema.PrioritizedPrimaryField == nil:
		panic(fmt.Sprintf("crudgorm: entity type %s has no primary key", stmt.Schema.Name))
	case len(stmt.Schema.PrimaryFields) > 1:
		panic(fmt.Sprintf("crudgorm: entity type %s has a composite primary key", stmt.Schema.Name))
	}

	var cfg options
	for _, opt := range opts {
		opt(&cfg)
	}

	// Find the generated columns by their role, not their name: soft-delete fields (gorm.DeletedAt)
	// and creation timestamps (CreatedAt or the autoCreateTime tag). Saving associations would let
	// a client insert or reassign related rows through the body.
	createOmitted := []string{clause.Associations}
	updateOmitted := []string{clause.Associations, stmt.Schema.PrioritizedPrimaryField.DBName}

	var createZeroed []*schema.Field

	for _, field := range stmt.Schema.Fields {
		if field.DBName == "" {
			continue
		}

		softDelete := field.FieldType == reflect.TypeFor[gorm.DeletedAt]()

		// Read-only fields, such as a `primaryKey;->` key, are left out of the insert.
		if softDelete || !field.Creatable {
			createZeroed = append(createZeroed, field)
		}

		switch {
		case softDelete:
			createOmitted = append(createOmitted, field.DBName)
			updateOmitted = append(updateOmitted, field.DBName)
		case field.AutoCreateTime > 0:
			updateOmitted = append(updateOmitted, field.DBName)
		}
	}

	checkFieldOptions(stmt.Schema, cfg, updateOmitted)

	// Clip the lists gorm receives, so an append by gorm or anyone else never writes into them.
	return &Repository[T]{
		db:              database,
		primaryKey:      stmt.Schema.PrioritizedPrimaryField,
		createOmitted:   slices.Clip(createOmitted),
		updateOmitted:   slices.Clip(slices.Concat(updateOmitted, cfg.immutableFields)),
		createZeroed:    createZeroed,
		immutableFields: slices.Clip(slices.Clone(cfg.immutableFields)),
		mutableFields:   slices.Clip(slices.Clone(cfg.mutableFields)),
	}
}

// DB returns the database the repository uses.
func (r *Repository[T]) DB() *gorm.DB {
	return r.db
}

// ImmutableFields returns a copy of the fields set with WithImmutableFields.
func (r *Repository[T]) ImmutableFields() []string {
	return slices.Clone(r.immutableFields)
}

// MutableFields returns a copy of the fields set with WithMutableFields.
func (r *Repository[T]) MutableFields() []string {
	return slices.Clone(r.mutableFields)
}

// Create inserts entity and reads the stored row back into it, so it carries every value the
// database generates, such as the ID and column defaults. Make generated fields read-only to ignore
// client values. Associations in entity are not saved.
func (r *Repository[T]) Create(ctx context.Context, entity *T) (err error) {
	if entity == nil {
		return crud.ErrNilEntity
	}

	// The insert leaves out read-only and soft-delete fields, so clear them in entity. Without
	// RETURNING (MySQL, MariaDB), gorm fills the key from the insert ID only when it is zero; a
	// client-sent ID would survive, and the read-back below would return another row.
	entityValue := reflect.ValueOf(entity).Elem()
	for _, field := range r.createZeroed {
		field.ReflectValueOf(ctx, entityValue).SetZero()
	}

	// Saving a soft-delete column would let a client insert a row that is already deleted.
	err = gorm.G[T](r.db).Omit(r.createOmitted...).Create(ctx, entity)
	if err != nil {
		return r.translateError(err, httpserver.ErrUnprocessableEntity)
	}

	// Only some databases return generated values on insert (RETURNING); MySQL and MariaDB do not.
	// Read the row into a fresh value, so entity holds exactly what was stored and no client value.
	keyValue, isZero := r.primaryKey.ValueOf(ctx, entityValue)
	if isZero {
		return nil
	}

	stored, err := gorm.G[T](r.db).Where(byPrimaryKey(keyValue)).First(ctx)
	if err != nil {
		return err
	}

	*entity = stored

	return nil
}

// DeleteByID deletes the entity with the given ID and returns the number of affected rows.
func (r *Repository[T]) DeleteByID(ctx context.Context, id uint) (rows int, err error) {
	rows, err = gorm.G[T](r.db).Where(byPrimaryKey(id)).Delete(ctx)

	return rows, r.translateError(err, httpserver.ErrConflict)
}

// GetByID returns the entity with the given ID, or crud.ErrEntityNotFound if none exists.
//
//nolint:ireturn // Generic function has to return type T.
func (r *Repository[T]) GetByID(ctx context.Context, id uint) (entity T, err error) {
	entity, err = gorm.G[T](r.db).Where(byPrimaryKey(id)).First(ctx)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return entity, crud.ErrEntityNotFound
	}

	return entity, err
}

// List returns all entities.
func (r *Repository[T]) List(ctx context.Context) (entities []T, err error) {
	return gorm.G[T](r.db).Find(ctx)
}

// Update writes entity to the row with the given ID and returns the number of affected rows.
// MySQL and MariaDB count only changed rows, so an update with unchanged values returns 0 and the
// service reports 404. Add clientFoundRows=true to the DSN to count matched rows instead.
func (r *Repository[T]) Update(
	ctx context.Context, id uint, entity *T,
) (rows int, err error) {
	if entity == nil {
		return 0, crud.ErrNilEntity
	}

	// gorm adds a non-zero primary key of entity to the WHERE clause, so a different ID would
	// silently match no row. Reject it instead, then set the key so entity carries the ID.
	entityValue := reflect.ValueOf(entity).Elem()

	keyValue, isZero := r.primaryKey.ValueOf(ctx, entityValue)
	if !isZero && !keyEquals(keyValue, id) {
		return 0, crud.ErrIDMismatch
	}

	err = r.primaryKey.Set(ctx, entityValue, id)
	if err != nil {
		return 0, err
	}

	// gorm's generics Updates takes the entity by value, so hooks with pointer receivers, such as
	// BeforeUpdate, fail with ErrInvalidValue (https://github.com/go-gorm/gorm/issues/7713). The
	// classic API takes the pointer. Hooks can change the update through tx.Statement, such as
	// SetColumn; Changed always reports false, because the repository does not load the stored row.
	query := r.db.WithContext(ctx).Model(entity).Where(byPrimaryKey(id))

	// Write every field, including zero values, so PUT replaces the entity. Without Select, gorm
	// skips zero values and a client could never clear a field or set a bool to false.
	if len(r.mutableFields) > 0 {
		query = query.Select(r.mutableFields)
	} else {
		//nolint:unqueryvet // Selects update columns, not a `SELECT *`.
		query = query.Select("*")
	}

	result := query.Omit(r.updateOmitted...).Updates(entity)
	err = r.translateError(result.Error, httpserver.ErrUnprocessableEntity)

	return int(result.RowsAffected), err
}

// translateError maps constraint violations to client errors, so they do not surface as 500. A
// foreign key violation gets foreignKey: on create and update the body references a missing row
// (422), on delete other rows still reference this one (409). It uses the dialector's
// ErrorTranslator directly, so gorm.Config.TranslateError is not required.
func (r *Repository[T]) translateError(err error, foreignKey httpserver.StatusError) error {
	if err == nil {
		return nil
	}

	if translator, ok := r.db.Dialector.(gorm.ErrorTranslator); ok {
		err = translator.Translate(err)
	}

	switch {
	case errors.Is(err, gorm.ErrDuplicatedKey):
		return httpserver.WithStatus(err, httpserver.ErrConflict)
	case errors.Is(err, gorm.ErrForeignKeyViolated):
		return httpserver.WithStatus(err, foreignKey)
	case errors.Is(err, gorm.ErrCheckConstraintViolated):
		return httpserver.WithStatus(err, httpserver.ErrUnprocessableEntity)
	default:
		return err
	}
}

// byPrimaryKey matches the row whose primary key is key, whatever the key column is named.
func byPrimaryKey(key any) clause.Eq {
	return clause.Eq{Column: clause.PrimaryColumn, Value: key}
}

// keyEquals reports whether key, a primary key value of any integer type or a pointer to one,
// equals id. It compares numbers, so a key type with its own String method cannot break it.
func keyEquals(key any, id uint) bool {
	value := reflect.Indirect(reflect.ValueOf(key))

	switch {
	case value.CanUint():
		return value.Uint() == uint64(id)
	case value.CanInt():
		//nolint:gosec // The non-negative check rules out an overflow.
		return value.Int() >= 0 && uint64(value.Int()) == uint64(id)
	default:
		return false
	}
}

// checkFieldOptions panics on field options that would fail only at request time: a name that is
// not a field of the entity, or mutable fields that are all protected, which would turn every
// update into a write of nothing and so into a 404. Names may be Go field names or column names,
// as in gorm's Select and Omit.
func checkFieldOptions(entity *schema.Schema, cfg options, updateOmitted []string) {
	for _, name := range slices.Concat(cfg.immutableFields, cfg.mutableFields) {
		if entity.LookUpField(name) == nil {
			panic(fmt.Sprintf("crudgorm: entity type %s has no field %q", entity.Name, name))
		}
	}

	if len(cfg.mutableFields) == 0 {
		return
	}

	protected := slices.Clone(updateOmitted)
	for _, name := range cfg.immutableFields {
		protected = append(protected, entity.LookUpField(name).DBName)
	}

	writable := slices.ContainsFunc(cfg.mutableFields, func(name string) bool {
		return !slices.Contains(protected, entity.LookUpField(name).DBName)
	})
	if !writable {
		panic(fmt.Sprintf("crudgorm: entity type %s has no writable mutable field", entity.Name))
	}
}
