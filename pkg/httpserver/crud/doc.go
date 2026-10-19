// Package crud provides generic create, read, update and delete endpoints for a single entity type.
//
// The package has three layers. A Repository persists entities, a Service holds the business logic,
// and a Controller exposes both as HTTP handlers with JSON bodies. NewService and NewController
// build the default service and controller, so a custom layer can replace any default.
// RegisterRoutes mounts a controller's handlers on a router. The crudgorm package provides a
// Repository backed by gorm:
//
//	repo := crudgorm.NewRepository[User](db, crudgorm.WithMutableFields("name"))
//	crud.RegisterRoutes(router, "/users", crud.NewController(crud.NewService(repo)))
//
// Any other storage works through your own Repository implementation.
package crud
