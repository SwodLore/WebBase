package middleware

import (
	"context"
	"net/http"
	"time"
)

// Timeout pone un plazo al context de cada petición.
//
// A partir de aquí, todo lo que respete el context —las consultas a la base de
// datos, las llamadas HTTP salientes— se cancela solo al cumplirse el plazo. Una
// consulta que se atasca deja de retener su conexión del pool en lugar de
// bloquearla indefinidamente, que es como un endpoint lento acaba tumbando
// endpoints que no tenían nada que ver.
//
// # Por qué no http.TimeoutHandler
//
// La biblioteca estándar trae http.TimeoutHandler, que además GARANTIZA una
// respuesta aunque el handler ignore el context. El precio es que, para poder
// descartar lo que el handler escribiera tarde, tiene que bufferizar la
// respuesta ENTERA en memoria: adiós al streaming y a las descargas grandes.
//
// Esta versión no da esa garantía —un handler que ignore el context seguirá
// corriendo— pero no bufferiza nada. Es el intercambio que hace también chi, y
// funciona siempre que los handlers propaguen el context, que es lo que hace
// todo el código de esta base.
//
// El plazo debe ser MENOR que el WriteTimeout del servidor. Si no, el servidor
// corta la conexión antes de que el handler llegue a responder y el cliente ve
// una conexión rota en lugar del error.
func Timeout(d time.Duration) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx, cancel := context.WithTimeout(r.Context(), d)

			// El cancel diferido libera el temporizador en cuanto la petición
			// termina, sin esperar al plazo. Olvidarlo mantiene vivo un
			// time.Timer por petición hasta que vence: la fuga clásica de
			// context.WithTimeout.
			defer cancel()

			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// MaxBodySize corta la lectura del cuerpo al superar el límite.
//
// httpx.Decode ya aplica el suyo, pero solo cubre las rutas que decodifican
// JSON. Como middleware, el límite protege TODAS: una subida de ficheros, un
// endpoint que lee el cuerpo a mano, o uno que ni lo mira mientras el cliente
// sigue enviando gigabytes.
//
// La diferencia importante con el de Decode es que aquí sí tenemos el
// ResponseWriter, así que MaxBytesReader puede cerrar la conexión en vez de
// limitarse a devolver un error de lectura.
func MaxBodySize(n int64) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Body != nil {
				r.Body = http.MaxBytesReader(w, r.Body, n)
			}
			next.ServeHTTP(w, r)
		})
	}
}
