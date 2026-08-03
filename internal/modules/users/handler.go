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
//
//	@Summary		Crear un usuario
//	@Description	Solo administradores. El alta pública es POST /api/v1/auth/register, que fuerza el rol "user".
//	@Tags			users
//	@Accept			json
//	@Produce		json
//	@Security		BearerAuth
//	@Param			body	body		CreateRequest	true	"Datos del usuario"
//	@Success		201		{object}	Response
//	@Failure		403		{object}	httpx.ErrorBody	"Se requiere rol admin"
//	@Failure		409		{object}	httpx.ErrorBody	"El correo ya está registrado"
//	@Failure		422		{object}	httpx.ErrorBody	"Datos inválidos"
//	@Router			/api/v1/users [post]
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
//
//	@Summary		Listar usuarios
//	@Description	Solo administradores. Los filtros desconocidos se ignoran en vez de dar error.
//	@Tags			users
//	@Produce		json
//	@Security		BearerAuth
//	@Param			search		query		string	false	"Busca en nombre y correo"
//	@Param			role		query		string	false	"Filtra por rol"	Enums(user, admin)
//	@Param			sort		query		string	false	"Orden; el prefijo - invierte"	Enums(created_at, -created_at, name, -name, email, -email)
//	@Param			page		query		int		false	"Página, desde 1"	default(1)
//	@Param			per_page	query		int		false	"Elementos por página, máximo 100"	default(20)
//	@Success		200			{object}	httpx.List[users.Response]
//	@Failure		403			{object}	httpx.ErrorBody	"Se requiere rol admin"
//	@Router			/api/v1/users [get]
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
//
//	@Summary		Ver un usuario
//	@Description	El dueño o un administrador.
//	@Tags			users
//	@Produce		json
//	@Security		BearerAuth
//	@Param			id	path		string	true	"Identificador (UUID)"
//	@Success		200	{object}	Response
//	@Failure		400	{object}	httpx.ErrorBody	"Identificador mal formado"
//	@Failure		403	{object}	httpx.ErrorBody	"Solo puedes consultar tu propio usuario"
//	@Failure		404	{object}	httpx.ErrorBody
//	@Router			/api/v1/users/{id} [get]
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
//
//	@Summary		Modificar un usuario
//	@Description	El dueño o un administrador. Solo se tocan los campos enviados. El rol únicamente lo puede cambiar un administrador; el correo no se puede cambiar por aquí.
//	@Tags			users
//	@Accept			json
//	@Produce		json
//	@Security		BearerAuth
//	@Param			id		path		string			true	"Identificador (UUID)"
//	@Param			body	body		UpdateRequest	true	"Campos a modificar"
//	@Success		200		{object}	Response
//	@Failure		403		{object}	httpx.ErrorBody	"No eres el dueño, o intentas cambiar el rol sin ser admin"
//	@Failure		404		{object}	httpx.ErrorBody
//	@Failure		422		{object}	httpx.ErrorBody	"Datos inválidos o campo desconocido"
//	@Router			/api/v1/users/{id} [patch]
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
//	@Summary		Borrar un usuario
//	@Description	Solo administradores.
//	@Tags			users
//	@Security		BearerAuth
//	@Param			id	path	string	true	"Identificador (UUID)"
//	@Success		204	"Usuario borrado"
//	@Failure		403	{object}	httpx.ErrorBody	"Se requiere rol admin"
//	@Failure		404	{object}	httpx.ErrorBody
//	@Router			/api/v1/users/{id} [delete]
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
