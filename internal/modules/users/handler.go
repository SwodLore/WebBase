package users

import (
	"net/http"
	"strings"

	"github.com/SwodLore/web-base/core/httpx"
)

// Handler es la capa HTTP del módulo.
//
// Un handler bien escrito es aburrido y hace siempre lo mismo, en este orden:
//
//  1. leer la entrada        (Decode, PathUUID, ParsePagination)
//  2. llamar al service      (una sola línea)
//  3. escribir la salida     (OK, Created, NoContent) o el error (Error)
//
// No hay lógica de negocio, no hay SQL, no hay `if` sobre tipos de error. Si un
// handler crece más allá de eso, lo que ha crecido pertenece al service.
type Handler struct {
	svc *Service
}

func NewHandler(svc *Service) *Handler {
	return &Handler{svc: svc}
}

// create atiende POST /users.
func (h *Handler) create(w http.ResponseWriter, r *http.Request) {
	req, err := httpx.Decode[CreateRequest](r)
	if err != nil {
		// Decode ya devuelve el error con su categoría: 400 si el JSON está
		// roto, 422 si un campo no cumple, 413 si el cuerpo es enorme.
		httpx.Error(w, r, err)
		return
	}

	u, err := h.svc.Create(r.Context(), req)
	if err != nil {
		// Y aquí llega ya un 409 si el correo está repetido, o un 500 si algo
		// se rompió. El handler no necesita distinguirlos.
		httpx.Error(w, r, err)
		return
	}

	// 201 y no 200: se ha creado un recurso nuevo.
	httpx.Created(w, NewResponse(u))
}

// list atiende GET /users.
func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()

	filter := Filter{
		Search: strings.TrimSpace(q.Get("search")),
		Role:   Role(q.Get("role")),
		Sort:   q.Get("sort"),
	}

	// Los parámetros de filtrado no se validan ni se rechazan: un ?role=marciano
	// simplemente no encuentra nada, y un ?sort=inventado cae en el orden por
	// defecto. Devolver un 422 por un parámetro de query desconocido rompe a los
	// clientes en cuanto añades o quitas una opción.
	pagination := httpx.ParsePagination(r)

	list, total, err := h.svc.List(r.Context(), filter, pagination)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}

	httpx.Paginated(w, newResponses(list), pagination, total)
}

// get atiende GET /users/{id}.
func (h *Handler) get(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.PathUUID(r, "id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}

	u, err := h.svc.ByIDFor(r.Context(), id)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}

	httpx.OK(w, NewResponse(u))
}

// update atiende PATCH /users/{id}.
func (h *Handler) update(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.PathUUID(r, "id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}

	req, err := httpx.Decode[UpdateRequest](r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}

	u, err := h.svc.UpdateFor(r.Context(), id, req)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}

	httpx.OK(w, NewResponse(u))
}

// destroy atiende DELETE /users/{id}.
//
// Se llama destroy y no delete porque delete es una función incorporada de Go.
// Usarla como nombre de método es legal pero la oculta dentro del método.
func (h *Handler) destroy(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.PathUUID(r, "id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}

	if err := h.svc.Delete(r.Context(), id); err != nil {
		httpx.Error(w, r, err)
		return
	}

	// 204: se hizo, y no hay nada que devolver.
	httpx.NoContent(w)
}
