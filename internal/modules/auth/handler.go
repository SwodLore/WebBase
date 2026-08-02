package auth

import (
	"net/http"

	"github.com/SwodLore/web-base/core/errs"
	"github.com/SwodLore/web-base/core/httpx"
	"github.com/SwodLore/web-base/core/identity"
	"github.com/SwodLore/web-base/internal/modules/users"
)

// Handler es la capa HTTP del módulo de autenticación.
type Handler struct {
	svc *Service
}

func NewHandler(svc *Service) *Handler {
	return &Handler{svc: svc}
}

// register atiende POST /auth/register.
func (h *Handler) register(w http.ResponseWriter, r *http.Request) {
	req, err := httpx.Decode[RegisterRequest](r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}

	u, pair, err := h.svc.Register(r.Context(), req)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}

	httpx.Created(w, AuthResponse{TokenPair: pair, User: users.NewResponse(u)})
}

// login atiende POST /auth/login.
func (h *Handler) login(w http.ResponseWriter, r *http.Request) {
	req, err := httpx.Decode[LoginRequest](r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}

	u, pair, err := h.svc.Login(r.Context(), req)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}

	// 200 y no 201: iniciar sesión no crea ningún recurso desde el punto de
	// vista del cliente.
	httpx.OK(w, AuthResponse{TokenPair: pair, User: users.NewResponse(u)})
}

// refresh atiende POST /auth/refresh.
//
// Es una ruta PÚBLICA, y tiene que serlo: se llama justo cuando el access token
// ha caducado, así que exigir uno válido haría imposible renovarlo. La
// credencial aquí es el propio refresh token, que viaja en el cuerpo.
func (h *Handler) refresh(w http.ResponseWriter, r *http.Request) {
	req, err := httpx.Decode[RefreshRequest](r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}

	u, pair, err := h.svc.Refresh(r.Context(), req.RefreshToken)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}

	httpx.OK(w, AuthResponse{TokenPair: pair, User: users.NewResponse(u)})
}

// logout atiende POST /auth/logout.
func (h *Handler) logout(w http.ResponseWriter, r *http.Request) {
	req, err := httpx.Decode[RefreshRequest](r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}

	if err := h.svc.Logout(r.Context(), req.RefreshToken); err != nil {
		httpx.Error(w, r, err)
		return
	}

	httpx.NoContent(w)
}

// logoutAll atiende POST /auth/logout-all. Requiere sesión.
func (h *Handler) logoutAll(w http.ResponseWriter, r *http.Request) {
	id, ok := identity.From(r.Context())
	if !ok {
		// No debería ocurrir: la ruta va detrás de RequireAuth. Se comprueba de
		// todos modos porque el coste es una línea y la alternativa —dar por
		// hecho que el middleware está puesto— convierte un error de cableado
		// en un fallo de seguridad.
		httpx.Error(w, r, errs.Unauthorized("se requiere autenticación"))
		return
	}

	if err := h.svc.LogoutAll(r.Context(), id.UserID); err != nil {
		httpx.Error(w, r, err)
		return
	}

	httpx.NoContent(w)
}

// me atiende GET /auth/me. Requiere sesión.
//
// El usuario se lee de la base de datos y no de las claims del token: el token
// solo lleva el identificador y el rol, y su contenido pudo quedarse obsoleto
// en cuanto se emitió. Si alguien cambia su nombre, este endpoint debe
// devolverlo ya, sin esperar a que caduque el token.
func (h *Handler) me(w http.ResponseWriter, r *http.Request) {
	id, ok := identity.From(r.Context())
	if !ok {
		httpx.Error(w, r, errs.Unauthorized("se requiere autenticación"))
		return
	}

	u, err := h.svc.Me(r.Context(), id.UserID)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}

	httpx.OK(w, users.NewResponse(u))
}
