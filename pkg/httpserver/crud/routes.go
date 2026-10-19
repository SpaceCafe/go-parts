package crud

import (
	"cmp"
	"net/http"
	"strings"
)

// Mux registers HTTP handlers. Both http.ServeMux and httpserver.Router implement it.
type Mux interface {
	Handle(pattern string, handler http.Handler)
}

// RegisterRoutes registers the CRUD routes of controller under prefix, such as "/users". A missing
// leading slash is added:
//
//	POST   /users       HandleCreate
//	GET    /users       HandleList
//	GET    /users/{id}  HandleGetByID
//	PUT    /users/{id}  HandleUpdate
//	DELETE /users/{id}  HandleDeleteByID
//
// The item routes use the {id} wildcard, so a nested prefix must name its own wildcards
// differently, such as "/orgs/{orgID}/users"; a second {id} makes the mux panic.
//
// Wrap the call in httpserver.Router.Group to add middleware to these routes only.
func RegisterRoutes(mux Mux, prefix string, controller Controller) {
	// A pattern's path must start with "/"; ServeMux would read "users/{id}" as a host and path.
	prefix = strings.TrimRight(prefix, "/")
	if prefix != "" && !strings.HasPrefix(prefix, "/") {
		prefix = "/" + prefix
	}

	// "/{$}" matches only the root itself; a bare "/" would match every path.
	collection := cmp.Or(prefix, "/{$}")

	mux.Handle(http.MethodPost+" "+collection, controller.HandleCreate())
	mux.Handle(http.MethodGet+" "+collection, controller.HandleList())
	mux.Handle(http.MethodGet+" "+prefix+"/{id}", controller.HandleGetByID())
	mux.Handle(http.MethodPut+" "+prefix+"/{id}", controller.HandleUpdate())
	mux.Handle(http.MethodDelete+" "+prefix+"/{id}", controller.HandleDeleteByID())
}
