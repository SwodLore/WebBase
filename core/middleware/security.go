package middleware

import (
	"net/http"
	"strconv"
	"time"
)

// SecurityOptions configura las cabeceras de seguridad.
type SecurityOptions struct {
	// HSTS activa Strict-Transport-Security.
	//
	// SOLO con HTTPS. Enviarla por HTTP no hace nada, pero activarla en un
	// dominio que aún no tiene certificado válido deja a los navegadores
	// negándose a conectar hasta que caduque el plazo, y no hay forma de
	// retirarla antes.
	HSTS bool

	// HSTSMaxAge es cuánto recuerda el navegador que este dominio es solo
	// HTTPS. 0 usa un año.
	HSTSMaxAge time.Duration
}

// SecurityHeaders añade las cabeceras de seguridad a cada respuesta.
//
// Están pensadas para una API que solo devuelve JSON. Si algún día esta base
// sirve HTML, la CSP necesita bastante más matiz que un default-src 'none'.
func SecurityHeaders(opts SecurityOptions) func(http.Handler) http.Handler {
	maxAge := opts.HSTSMaxAge
	if maxAge <= 0 {
		maxAge = 365 * 24 * time.Hour
	}
	hsts := "max-age=" + strconv.Itoa(int(maxAge.Seconds())) + "; includeSubDomains"

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			h := w.Header()

			// Sin esto, el navegador puede ignorar el Content-Type y adivinar
			// el tipo por el contenido. Un JSON que empieza pareciéndose a HTML
			// podría ejecutarse como HTML, y con él el script que lleve dentro.
			h.Set("X-Content-Type-Options", "nosniff")

			// Impide que la respuesta se muestre dentro de un <iframe> ajeno.
			// En una API no debería importar, pero un endpoint que devuelva
			// HTML por error queda cubierto igualmente.
			h.Set("X-Frame-Options", "DENY")

			// No envíes la URL de esta petición al navegar a otro sitio. Las
			// URLs de una API llevan identificadores y a veces tokens.
			h.Set("Referrer-Policy", "no-referrer")

			// Una API JSON no carga nada: ni scripts, ni imágenes, ni estilos.
			// Declararlo convierte cualquier intento en un error del navegador.
			h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")

			// Ninguna respuesta de esta API debería quedar en una caché
			// intermedia: casi todas dependen de quién pregunta.
			h.Set("Cache-Control", "no-store")

			if opts.HSTS {
				h.Set("Strict-Transport-Security", hsts)
			}

			next.ServeHTTP(w, r)
		})
	}
}
