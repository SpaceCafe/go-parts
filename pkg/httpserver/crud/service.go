package crud

import (
	"context"
)

var _ Service[any] = (*DefaultService[any])(nil)

// Service holds the business logic between a Controller and a Repository.
type Service[T any] interface {
	Create(ctx context.Context, entity *T) (err error)
	DeleteByID(ctx context.Context, id uint) (err error)
	GetByID(ctx context.Context, id uint) (entity T, err error)
	List(ctx context.Context) (entities []T, err error)
	Update(ctx context.Context, id uint, entity *T) (err error)
}

// DefaultService implements Service by delegating to a Repository. It returns ErrEntityNotFound
// when an operation matches no entity.
type DefaultService[T any] struct {
	Repository Repository[T]
}

// NewService returns a DefaultService that uses repository. It panics if repository is nil.
func NewService[T any](repository Repository[T]) *DefaultService[T] {
	if isNil(repository) {
		panic("crud: repository must not be nil")
	}

	return &DefaultService[T]{Repository: repository}
}

// Create stores entity.
func (s *DefaultService[T]) Create(ctx context.Context, entity *T) (err error) {
	return s.Repository.Create(ctx, entity)
}

// DeleteByID deletes the entity with the given ID, or returns ErrEntityNotFound if none exists.
func (s *DefaultService[T]) DeleteByID(ctx context.Context, id uint) (err error) {
	rows, err := s.Repository.DeleteByID(ctx, id)
	if err != nil {
		return err
	}

	if rows == 0 {
		return ErrEntityNotFound
	}

	return nil
}

// GetByID returns the entity with the given ID, or ErrEntityNotFound if none exists.
//
//nolint:ireturn // Generic function has to return type T.
func (s *DefaultService[T]) GetByID(ctx context.Context, id uint) (entity T, err error) {
	return s.Repository.GetByID(ctx, id)
}

// List returns all entities, or an empty slice if none exist.
func (s *DefaultService[T]) List(ctx context.Context) (entities []T, err error) {
	entities, err = s.Repository.List(ctx)
	if err != nil {
		return nil, err
	}

	if entities == nil {
		entities = []T{}
	}

	return entities, nil
}

// Update writes entity to the entity with the given ID, or returns ErrEntityNotFound if none
// exists.
func (s *DefaultService[T]) Update(ctx context.Context, id uint, entity *T) (err error) {
	rows, err := s.Repository.Update(ctx, id, entity)
	if err != nil {
		return err
	}

	if rows == 0 {
		return ErrEntityNotFound
	}

	return nil
}
