// Package crudgorm implements the crud.Repository interface with gorm. Import it to back the crud
// package with a database; the crud package itself does not depend on gorm.
//
//	repo := crudgorm.NewRepository[User](db, crudgorm.WithMutableFields("name"))
//	crud.RegisterRoutes(router, "/users", crud.NewController(crud.NewService(repo)))
//
// On create, Repository stores what the client sends, including an ID. Make generated fields
// read-only to ignore client values, or embed Model, which does this for ID, CreatedAt and
// UpdatedAt:
//
//	ID        uint      `gorm:"primaryKey;->"`
//	CreatedAt time.Time `gorm:"->;default:CURRENT_TIMESTAMP"`
//
// Generated columns are recognized by their role, not their name: the primary key, creation
// timestamps (CreatedAt or the autoCreateTime tag) and soft-delete fields (gorm.DeletedAt). On
// update, none of them is written; on create, soft-delete fields are not. Associations are never
// saved. Lookups use the primary key column, whatever it is named. Entities need exactly one
// primary key.
package crudgorm
