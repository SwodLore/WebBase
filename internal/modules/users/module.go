package users

import (
	"github.com/go-chi/chi/v5"

	"github.com/SwodLore/web-base/core/middleware"
	"github.com/SwodLore/web-base/core/module"
)

var _ module.Module = (*Module)(nil)

// Module conecta el módulo de usuarios con el router.
//
// Es la única parte del paquete que sabe de rutas. El handler no conoce su
// propia URL, lo que permite montar el módulo en otro prefijo sin tocarlo.
type Module struct {
	handler  *Handler
	verifier middleware.Verifier
}

func NewModule(handler *Handler, verifier middleware.Verifier) *Module {
	return &Module{handler: handler, verifier: verifier}
}

func (m *Module) Name() string { return "users" }

// Mount registra las rutas del módulo.
//
// El prefijo lo elige el propio módulo, así que todo lo que hay que saber sobre
// las URL de usuarios está en este archivo y no en una tabla central de rutas.
//
// La versión va en la ruta (/api/v1) y no en una cabecera: se ve en los logs,
// se puede compartir por chat, y publicar una v2 junto a la v1 es montar otro
// módulo, no negociar cabeceras.
// Aquí NO hay ninguna ruta pública. Darse de alta se hace por
// POST /api/v1/auth/register, que fuerza el rol "user"; si la creación de
// usuarios estuviera abierta aquí, cualquiera podría crearse un administrador.
func (m *Module) Mount(r chi.Router) {
	r.Route("/api/v1/users", func(r chi.Router) {
		// Todo lo de dentro exige sesión. Un Use al principio del bloque es
		// mejor que repetirlo ruta por ruta: al añadir una nueva queda
		// protegida por omisión, en lugar de quedar abierta si a alguien se le
		// olvida.
		r.Use(middleware.RequireAuth(m.verifier))

		// ── Solo administradores ──
		//
		// Listar todos los usuarios, crear cuentas con el rol que sea y borrar
		// son operaciones de administración.
		r.Group(func(r chi.Router) {
			r.Use(middleware.RequireRole(RoleAdmin.String()))

			r.Post("/", m.handler.create)
			r.Get("/", m.handler.list)
			r.Delete("/{id}", m.handler.destroy)
		})

		// ── Autenticados: el dueño o un administrador ──
		//
		// Esta comprobación NO puede ser un middleware: depende de comparar el
		// {id} de la URL con quien llama, y eso es una regla del dominio, no de
		// la ruta. Vive en el service, que es donde se puede probar sin HTTP.
		r.Get("/{id}", m.handler.get)
		r.Patch("/{id}", m.handler.update)
	})
}
