package crud

import (
	"net/http"
	"strings"

	"github.com/spacecafe/go-parts/pkg/httpserver"
	"github.com/spacecafe/go-parts/pkg/validate"
)

var _ Controller = (*DefaultController[any])(nil)

// Controller provides the HTTP handlers for the CRUD operations on one entity type.
type Controller interface {
	HandleCreate() (fn http.HandlerFunc)
	HandleDeleteByID() (fn http.HandlerFunc)
	HandleGetByID() (fn http.HandlerFunc)
	HandleList() (fn http.HandlerFunc)
	HandleUpdate() (fn http.HandlerFunc)
}

// DefaultController implements Controller with JSON request and response bodies. It reads the
// entity ID from the "id" path value.
type DefaultController[T any] struct {
	Service Service[T]
}

// NewController returns a DefaultController that delegates to service. It panics if service is
// nil.
func NewController[T any](service Service[T]) *DefaultController[T] {
	if isNil(service) {
		panic("crud: service must not be nil")
	}

	return &DefaultController[T]{Service: service}
}

// HandleCreate decodes an entity from the JSON body, creates it and responds with 201 and the
// created entity.
func (c *DefaultController[T]) HandleCreate() http.HandlerFunc {
	return func(resp http.ResponseWriter, req *http.Request) {
		var entity T

		err := httpserver.GetJSONBody(req, &entity)
		if err != nil {
			httpserver.Abort(resp, req, httpserver.StatusCode(err), err)

			return
		}

		err = c.Service.Create(req.Context(), &entity)
		if err != nil {
			httpserver.Abort(resp, req, httpserver.StatusCode(err), err)

			return
		}

		httpserver.ServeJSON(resp, req, http.StatusCreated, entity)
	}
}

// HandleDeleteByID deletes the entity with the ID from the path and responds with 204.
func (c *DefaultController[T]) HandleDeleteByID() http.HandlerFunc {
	return func(resp http.ResponseWriter, req *http.Request) {
		var id uint

		err := httpserver.GetPathValue(req, &id, "id", 0, validate.Positive)
		if err != nil {
			httpserver.Abort(resp, req, httpserver.StatusCode(err), err)

			return
		}

		err = c.Service.DeleteByID(req.Context(), id)
		if err != nil {
			httpserver.Abort(resp, req, httpserver.StatusCode(err), err)

			return
		}

		resp.WriteHeader(http.StatusNoContent)
	}
}

// HandleGetByID responds with 200 and the entity with the ID from the path.
func (c *DefaultController[T]) HandleGetByID() http.HandlerFunc {
	return func(resp http.ResponseWriter, req *http.Request) {
		var (
			id     uint
			entity T
		)

		err := httpserver.GetPathValue(req, &id, "id", 0, validate.Positive)
		if err != nil {
			httpserver.Abort(resp, req, httpserver.StatusCode(err), err)

			return
		}

		entity, err = c.Service.GetByID(req.Context(), id)
		if err != nil {
			httpserver.Abort(resp, req, httpserver.StatusCode(err), err)

			return
		}

		httpserver.ServeJSON(resp, req, http.StatusOK, entity)
	}
}

// HandleList responds with 200 and all entities as a JSON array.
func (c *DefaultController[T]) HandleList() http.HandlerFunc {
	return func(resp http.ResponseWriter, req *http.Request) {
		entities, err := c.Service.List(req.Context())
		if err != nil {
			httpserver.Abort(resp, req, httpserver.StatusCode(err), err)

			return
		}

		httpserver.ServeJSON(resp, req, http.StatusOK, entities)
	}
}

// HandleUpdate updates the entity with the ID from the path using the JSON body. It responds with
// 200 and the stored entity, or with 204 if the client sent "Prefer: return=minimal".
func (c *DefaultController[T]) HandleUpdate() http.HandlerFunc {
	return func(resp http.ResponseWriter, req *http.Request) {
		var (
			entity T
			id     uint
		)

		// Every response, error or not, can depend on the Prefer header, so caches must key on it
		// (RFC 7240).
		resp.Header().Add("Vary", "Prefer")

		err := httpserver.GetPathValue(req, &id, "id", 0, validate.Positive)
		if err != nil {
			httpserver.Abort(resp, req, httpserver.StatusCode(err), err)

			return
		}

		err = httpserver.GetJSONBody(req, &entity)
		if err != nil {
			httpserver.Abort(resp, req, httpserver.StatusCode(err), err)

			return
		}

		err = c.Service.Update(req.Context(), id, &entity)
		if err != nil {
			httpserver.Abort(resp, req, httpserver.StatusCode(err), err)

			return
		}

		if preferMinimal(req) {
			resp.Header().Set("Preference-Applied", "return=minimal")
			resp.WriteHeader(http.StatusNoContent)

			return
		}

		entity, err = c.Service.GetByID(req.Context(), id)
		if err != nil {
			httpserver.Abort(resp, req, httpserver.StatusCode(err), err)

			return
		}

		httpserver.ServeJSON(resp, req, http.StatusOK, entity)
	}
}

// preferMinimal reports whether the client sent "Prefer: return=minimal" (RFC 7240) and accepts a
// response without the updated entity.
func preferMinimal(req *http.Request) bool {
	for _, header := range req.Header.Values("Prefer") {
		for pref := range strings.SplitSeq(header, ",") {
			// A preference can carry parameters after ";", such as "return=minimal; foo=bar", and
			// its value can be quoted, such as return="minimal".
			token, _, _ := strings.Cut(pref, ";")
			name, value, _ := strings.Cut(token, "=")

			if strings.EqualFold(strings.TrimSpace(name), "return") &&
				strings.EqualFold(strings.Trim(strings.TrimSpace(value), `"`), "minimal") {
				return true
			}
		}
	}

	return false
}
