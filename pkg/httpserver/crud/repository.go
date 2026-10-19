package crud

import (
	"context"
	"errors"

	"github.com/spacecafe/go-parts/pkg/httpserver"
)

var (
	errIDMismatch     = errors.New("crud: entity ID does not match the requested ID")
	errEntityNotFound = errors.New("crud: entity not found")

	// ErrNilEntity is returned when a nil entity is passed to a repository method.
	ErrNilEntity = errors.New("crud: entity must not be nil")

	// ErrEntityNotFound is returned when no entity matches the given ID. It maps to 404.
	ErrEntityNotFound = httpserver.WithStatus(errEntityNotFound, httpserver.ErrNotFound)

	// ErrIDMismatch is returned when the entity's ID differs from the requested ID. It maps to 400.
	ErrIDMismatch = httpserver.WithStatus(errIDMismatch, httpserver.ErrBadRequest)
)

// Repository persists entities of type T. Methods that return rows report the number of affected
// rows; 0 means that no entity matched the ID. GetByID must return ErrEntityNotFound when no entity
// has the ID, because the service passes its result through unchecked.
type Repository[T any] interface {
	Create(ctx context.Context, entity *T) (err error)
	DeleteByID(ctx context.Context, id uint) (rows int, err error)
	GetByID(ctx context.Context, id uint) (entity T, err error)
	List(ctx context.Context) (entities []T, err error)
	Update(ctx context.Context, id uint, entity *T) (rows int, err error)
}
