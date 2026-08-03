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
//
//	@Summary		Registrar una cuenta
//	@Description	Crea un usuario y abre sesión. El rol es SIEMPRE "user": el campo no existe en el cuerpo y enviarlo da 422.
//	@Tags			auth
//	@Accept			json
//	@Produce		json
//	@Param			body	body		RegisterRequest	true	"Datos del alta"
//	@Success		201		{object}	AuthResponse
//	@Failure		422		{object}	httpx.ErrorBody	"Datos inválidos o campo desconocido"
//	@Failure		409		{object}	httpx.ErrorBody	"El correo ya está registrado"
//	@Failure		429		{object}	httpx.ErrorBody	"Demasiados intentos"
//	@Router			/api/v1/auth/register [post]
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
//
//	@Summary		Iniciar sesión
//	@Description	Un correo inexistente y una contraseña incorrecta devuelven exactamente la misma respuesta, para no revelar qué cuentas existen.
//	@Tags			auth
//	@Accept			json
//	@Produce		json
//	@Param			body	body		LoginRequest	true	"Credenciales"
//	@Success		200		{object}	AuthResponse
//	@Failure		401		{object}	httpx.ErrorBody	"Credenciales incorrectas"
//	@Failure		429		{object}	httpx.ErrorBody	"Demasiados intentos"
//	@Router			/api/v1/auth/login [post]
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
//	@Summary		Renovar la sesión
//	@Description	Canjea un refresh token por un par nuevo. El token usado queda invalidado (rotación): si alguien reutiliza uno ya gastado, se cierran TODAS las sesiones del usuario.
//	@Tags			auth
//	@Accept			json
//	@Produce		json
//	@Param			body	body		RefreshRequest	true	"El refresh token"
//	@Success		200		{object}	AuthResponse
//	@Failure		401		{object}	httpx.ErrorBody	"Sesión inválida o caducada"
//	@Router			/api/v1/auth/refresh [post]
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
//
//	@Summary		Cerrar esta sesión
//	@Description	Revoca el refresh token indicado. No falla aunque el token no exista: cerrar sesión debe funcionar siempre.
//	@Tags			auth
//	@Accept			json
//	@Param			body	body	RefreshRequest	true	"El refresh token"
//	@Success		204		"Sesión cerrada"
//	@Router			/api/v1/auth/logout [post]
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
//
//	@Summary		Cerrar todas las sesiones
//	@Description	Revoca todas las sesiones del usuario, en todos sus dispositivos.
//	@Tags			auth
//	@Security		BearerAuth
//	@Success		204		"Sesiones cerradas"
//	@Failure		401		{object}	httpx.ErrorBody
//	@Router			/api/v1/auth/logout-all [post]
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
//	@Summary		Mi perfil
//	@Description	Devuelve el usuario de la sesión actual, leído de la base de datos y no del token: un cambio de nombre se ve sin esperar a que el token caduque.
//	@Tags			auth
//	@Produce		json
//	@Security		BearerAuth
//	@Success		200	{object}	users.Response
//	@Failure		401	{object}	httpx.ErrorBody
//	@Router			/api/v1/auth/me [get]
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
