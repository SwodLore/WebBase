// Package router arma el router base con la cadena de middleware que esta base
// impone a todas las peticiones.
package router

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	chimw "github.com/go-chi/chi/v5/middleware"
	"github.com/go-chi/cors"

	"github.com/SwodLore/web-base/core/errs"
	"github.com/SwodLore/web-base/core/httpx"
	"github.com/SwodLore/web-base/core/middleware"
	"github.com/SwodLore/web-base/core/module"
)

// Options son los datos que el router base necesita de la aplicación.
//
// Es un struct y no una lista de parámetros porque va a crecer (rate limiting,
// timeouts, tamaño máximo de body…), y añadir un campo no rompe a quien ya
// llama a New; añadir un parámetro, sí.
type Options struct {
	Logger *slog.Logger

	// CORSOrigins son los orígenes del frontend autorizados.
	CORSOrigins []string

	// TrustProxyHeaders activa la lectura de X-Forwarded-For y X-Real-IP.
	//
	// Actívalo SOLO si hay un reverse proxy delante que reescriba esas
	// cabeceras. Si el proceso está expuesto directamente a internet, cualquier
	// cliente puede enviarlas con el valor que quiera y falsear su IP, con lo
	// que se saltaría el rate limiting por IP.
	TrustProxyHeaders bool

	// RequestTimeout es el plazo del context de cada petición. 0 lo desactiva.
	RequestTimeout time.Duration

	// MaxBodyBytes limita el tamaño del cuerpo. 0 lo desactiva.
	MaxBodyBytes int64

	// HSTS activa Strict-Transport-Security. Solo con HTTPS.
	HSTS bool

	// RateLimiter aplica el límite general. nil lo desactiva.
	RateLimiter middleware.Limiter
}

// New devuelve un router con la cadena base ya instalada.
//
// El orden importa y no es arbitrario. Los middlewares se ejecutan de fuera
// hacia dentro, en el orden en que se declaran:
//
//  1. RealIP        corrige r.RemoteAddr antes de que nadie lo lea, incluido el
//     rate limiting, que sin la IP correcta limitaría al proxy.
//  2. RequestID     genera el identificador con el que el logger etiqueta todo.
//  3. RequestLogger a partir de aquí, toda petición queda registrada pase lo que pase.
//  4. Recoverer     convierte un pánico en un 500; va por dentro del logger,
//     para que ese 500 se registre en lugar de perderse.
//  5. Security      cabeceras de seguridad en TODA respuesta, también en los errores.
//  6. CORS          responde los preflight OPTIONS sin molestar a los handlers.
//  7. RateLimit     descarta el exceso antes de gastar nada en él.
//  8. MaxBodySize   nadie lee un cuerpo sin límite.
//  9. Timeout       el plazo empieza a contar lo más tarde posible, para no
//     gastarlo en el trabajo de los middlewares anteriores.
func New(opts Options) *chi.Mux {
	r := chi.NewRouter()

	if opts.TrustProxyHeaders {
		r.Use(chimw.RealIP)
	}

	r.Use(chimw.RequestID)
	r.Use(middleware.RequestLogger(opts.Logger))
	r.Use(middleware.Recoverer)

	r.Use(middleware.SecurityHeaders(middleware.SecurityOptions{HSTS: opts.HSTS}))

	r.Use(cors.Handler(cors.Options{
		AllowedOrigins:   opts.CORSOrigins,
		AllowedMethods:   []string{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"},
		AllowedHeaders:   []string{"Accept", "Authorization", "Content-Type", "X-CSRF-Token"},
		AllowCredentials: false,
		MaxAge:           300,
	}))

	// Después de CORS: un preflight OPTIONS es barato y rechazarlo con un 429
	// deja al navegador sin saber si la petición real estaba permitida.
	if opts.RateLimiter != nil {
		r.Use(middleware.RateLimit(opts.RateLimiter, middleware.ByIP))
	}

	if opts.MaxBodyBytes > 0 {
		r.Use(middleware.MaxBodySize(opts.MaxBodyBytes))
	}

	if opts.RequestTimeout > 0 {
		r.Use(middleware.Timeout(opts.RequestTimeout))
	}

	// Sin esto, chi responde a una ruta inexistente con "404 page not found" en
	// texto plano. Un cliente que siempre parsea JSON se atraganta justo cuando
	// más necesita entender qué pasó: cuando se equivocó de URL.
	r.NotFound(func(w http.ResponseWriter, r *http.Request) {
		httpx.Error(w, r, errs.NotFound("recurso"))
	})

	r.MethodNotAllowed(func(w http.ResponseWriter, r *http.Request) {
		httpx.Error(w, r, errs.MethodNotAllowed(r.Method))
	})

	return r
}

// Mount registra cada módulo sobre r y deja constancia en el log de arranque.
//
// Es variádica para que la lista de módulos de la aplicación se lea de un
// vistazo en la llamada, que es el índice de features del proyecto.
func Mount(r chi.Router, log *slog.Logger, modules ...module.Module) {
	for _, m := range modules {
		m.Mount(r)
		log.Info("módulo montado", slog.String("module", m.Name()))
	}
}
