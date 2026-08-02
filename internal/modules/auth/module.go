package auth

import (
	"github.com/go-chi/chi/v5"

	"github.com/SwodLore/web-base/core/middleware"
	"github.com/SwodLore/web-base/core/module"
)

var _ module.Module = (*Module)(nil)

// Module conecta el módulo de autenticación con el router.
type Module struct {
	handler  *Handler
	verifier middleware.Verifier
	limiter  middleware.Limiter
}

// NewModule recibe el verificador porque este módulo tiene rutas propias que
// requieren sesión (/me, /logout-all), y un limitador propio y más estricto que
// el general para las rutas donde se prueban credenciales.
//
// limiter puede ser nil: entonces solo se aplica el límite general del router.
func NewModule(handler *Handler, verifier middleware.Verifier, limiter middleware.Limiter) *Module {
	return &Module{handler: handler, verifier: verifier, limiter: limiter}
}

func (m *Module) Name() string { return "auth" }

// Mount registra las rutas.
//
// La separación entre públicas y protegidas es explícita y visual: dos grupos,
// y el segundo con su middleware justo encima. Se ve de un vistazo qué está
// abierto, que es exactamente lo que hay que poder auditar de un archivo así.
func (m *Module) Mount(r chi.Router) {
	r.Route("/api/v1/auth", func(r chi.Router) {
		// ── Públicas y limitadas ──
		//
		// Tienen que ser públicas: son los caminos por los que se CONSIGUE una
		// sesión. refresh también, porque se llama justo cuando el access token
		// ya caducó; su credencial es el refresh token del cuerpo.
		//
		// Y precisamente por ser públicas llevan un límite mucho más estricto
		// que el general. Aquí se prueban credenciales, así que sin límite un
		// atacante puede lanzar fuerza bruta a la velocidad que su red permita.
		// bcrypt lo encarece, pero gasta CPU DE NUESTRO SERVIDOR: sin límite,
		// el ataque de contraseñas es además una denegación de servicio.
		r.Group(func(r chi.Router) {
			if m.limiter != nil {
				r.Use(middleware.RateLimit(m.limiter, middleware.ByIP))
			}

			r.Post("/register", m.handler.register)
			r.Post("/login", m.handler.login)
			r.Post("/refresh", m.handler.refresh)
		})

		// logout queda fuera del límite estricto: no prueba credenciales, y que
		// alguien no pueda cerrar sesión por haber agotado su cuota es peor que
		// el abuso que evitaría.
		r.Post("/logout", m.handler.logout)

		// ── Con sesión ──
		//
		// r.Group crea un subrouter que comparte el prefijo pero añade
		// middleware. Es la forma de proteger un subconjunto de rutas sin
		// partir el bloque ni repetir la ruta base.
		r.Group(func(r chi.Router) {
			r.Use(middleware.RequireAuth(m.verifier))

			r.Get("/me", m.handler.me)
			r.Post("/logout-all", m.handler.logoutAll)
		})
	})
}
