package middleware

import (
	"net/http"
	"strings"

	"github.com/SwodLore/web-base/core/errs"
	"github.com/SwodLore/web-base/core/httpx"
	"github.com/SwodLore/web-base/core/identity"
	"github.com/SwodLore/web-base/core/token"
)

// Verifier comprueba un token de acceso.
//
// Interface del lado del consumidor, otra vez: *token.JWT lo satisface sin
// importar este paquete. Además permite probar el middleware sin firmar JWT de
// verdad.
type Verifier interface {
	Verify(raw string) (token.Claims, error)
}

// RequireAuth exige un token de acceso válido.
//
// Es el equivalente a un Guard de NestJS. Si el token es válido, deja la
// identidad en el context y sigue; si no, corta con un 401 y el handler nunca
// llega a ejecutarse.
//
// Ese "nunca llega a ejecutarse" es lo importante: la autorización no puede
// depender de que cada handler se acuerde de comprobarla. Aquí basta con no
// envolver una ruta para dejarla abierta, que es un error visible al leer el
// módulo; con la comprobación dentro de cada handler, el error es una línea que
// falta y no se ve.
func RequireAuth(v Verifier) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			raw, err := bearerToken(r)
			if err != nil {
				httpx.Error(w, r, err)
				return
			}

			claims, err := v.Verify(raw)
			if err != nil {
				httpx.Error(w, r, err)
				return
			}

			ctx := identity.Into(r.Context(), identity.Identity{
				UserID: claims.UserID,
				Role:   claims.Role,
			})

			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// RequireRole exige que quien llama tenga alguno de los roles indicados.
//
// Debe ir DESPUÉS de RequireAuth en la cadena: lee la identidad que aquel deja
// en el context. Si se pone antes, no encuentra ninguna y responde 401 a todo,
// lo que al menos falla de forma segura.
//
//	r.Use(middleware.RequireAuth(jwt))
//	r.Use(middleware.RequireRole("admin"))
func RequireRole(roles ...string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			id, ok := identity.From(r.Context())
			if !ok {
				// 401 y no 403: no sabemos quién es. Falta autenticación, no
				// permisos.
				httpx.Error(w, r, errs.Unauthorized("se requiere autenticación"))
				return
			}

			for _, role := range roles {
				if id.Role == role {
					next.ServeHTTP(w, r)
					return
				}
			}

			// 403: sabemos quién eres y no te alcanza. El mensaje no dice qué
			// rol haría falta; eso es información sobre el sistema que quien no
			// tiene permiso no necesita.
			httpx.Error(w, r, errs.Forbidden("no tienes permiso para esta operación"))
		})
	}
}

// OptionalAuth deja la identidad en el context si hay un token válido, pero no
// exige ninguno.
//
// Para rutas que sirven a todo el mundo y enseñan algo más a quien ha iniciado
// sesión. Un token roto se ignora en silencio en lugar de dar 401: la ruta es
// pública, así que un token malo no debería impedir el acceso.
func OptionalAuth(v Verifier) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			raw, err := bearerToken(r)
			if err != nil {
				next.ServeHTTP(w, r)
				return
			}

			claims, err := v.Verify(raw)
			if err != nil {
				next.ServeHTTP(w, r)
				return
			}

			ctx := identity.Into(r.Context(), identity.Identity{
				UserID: claims.UserID,
				Role:   claims.Role,
			})
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// bearerToken extrae el token de la cabecera Authorization.
//
// El formato es "Bearer <token>", y el esquema se compara sin distinguir
// mayúsculas porque el RFC 7235 lo declara insensible a ellas: un cliente que
// mande "bearer" está en su derecho.
func bearerToken(r *http.Request) (string, error) {
	header := r.Header.Get("Authorization")
	if header == "" {
		return "", errs.Unauthorized("falta la cabecera Authorization").
			WithCode("missing_token")
	}

	scheme, value, found := strings.Cut(header, " ")
	if !found || !strings.EqualFold(scheme, "Bearer") {
		return "", errs.Unauthorized("el formato debe ser: Authorization: Bearer <token>").
			WithCode("invalid_auth_header")
	}

	value = strings.TrimSpace(value)
	if value == "" {
		return "", errs.Unauthorized("el token está vacío").WithCode("missing_token")
	}

	return value, nil
}
