// Package openapi sirve la documentación interactiva de la API.
//
// La especificación NO se escribe a mano: la genera swaggo leyendo las
// anotaciones de los handlers (`make docs`). Es la única forma de que no se
// desincronice — una documentación escrita aparte empieza siendo correcta y
// deja de serlo en el primer cambio que alguien olvide reflejar.
package openapi

import (
	"net/http"

	"github.com/go-chi/chi/v5"
	httpSwagger "github.com/swaggo/http-swagger"

	"github.com/SwodLore/web-base/core/module"

	// Importado solo por su init(), que registra la especificación generada.
	// Sin esta línea, httpSwagger no encuentra nada que servir.
	_ "github.com/SwodLore/web-base/docs/openapi"
)

var _ module.Module = (*Module)(nil)

// Module expone Swagger UI.
type Module struct{}

func New() *Module { return &Module{} }

func (m *Module) Name() string { return "openapi" }

// Mount registra la interfaz en /swagger.
func (m *Module) Mount(r chi.Router) {
	r.Route("/swagger", func(r chi.Router) {
		r.Use(cspParaSwagger)

		// La redirección va DENTRO del subrouter, no fuera.
		//
		// r.Route monta un subrouter que se queda con /swagger y todo lo que
		// cuelgue de él, así que un r.Get("/swagger", …) declarado al lado nunca
		// llegaría a ejecutarse. Aquí, "/" es exactamente la petición a /swagger
		// sin barra final, que es lo que la gente escribe.
		r.Get("/", func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/swagger/index.html", http.StatusMovedPermanently)
		})

		r.Get("/*", httpSwagger.Handler(httpSwagger.URL("/swagger/doc.json")))
	})
}

// cspParaSwagger relaja la Content-Security-Policy solo en estas rutas.
//
// El middleware de seguridad global envía `default-src 'none'`, que es lo
// correcto para una API que solo devuelve JSON: así el navegador no carga NADA.
// Pero Swagger UI es una página web de verdad, con su JavaScript y sus estilos,
// y esa política la deja en blanco.
//
// La solución no es relajar la política global —eso perdería la protección en
// las 20 rutas que sí son JSON para arreglar 1 que no lo es— sino sobrescribirla
// aquí. Como este middleware corre DESPUÉS del global, su Set gana.
//
// 'unsafe-inline' es necesario porque Swagger UI inyecta estilos y un script de
// arranque en línea. Es una concesión real, y la razón de más para no dejar esta
// ruta abierta en producción sin pensarlo.
func cspParaSwagger(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy",
			"default-src 'self'; "+
				"script-src 'self' 'unsafe-inline'; "+
				"style-src 'self' 'unsafe-inline'; "+
				"img-src 'self' data:; "+
				"frame-ancestors 'none'")

		next.ServeHTTP(w, r)
	})
}
