package middleware

import (
	"fmt"
	"net/http"
	"runtime/debug"

	"github.com/SwodLore/web-base/core/errs"
	"github.com/SwodLore/web-base/core/httpx"
)

// Recoverer atrapa los pánicos de los handlers y los convierte en un 500 con
// el mismo formato JSON que cualquier otro error de la API.
//
// Sustituye al Recoverer de chi, que escribe el stack trace en stdout al margen
// de slog —invisible para tu agregador de logs— y devuelve un 500 con el cuerpo
// vacío, que el cliente no puede distinguir de una caída de red.
//
// Un pánico siempre es un bug: un índice fuera de rango, un puntero nil. Nunca
// se usa para control de flujo. Que exista este middleware no es permiso para
// provocarlos, sino la garantía de que uno solo tumba una petición y no el
// proceso entero con todas las peticiones que tuviera en vuelo.
func Recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			rec := recover()
			if rec == nil {
				return
			}

			// ErrAbortHandler es el único pánico intencionado de net/http: es
			// como httputil.ReverseProxy dice "corta la conexión y no
			// registres nada". Atraparlo rompería ese contrato, así que lo
			// relanzamos para que lo gestione el servidor.
			if rec == http.ErrAbortHandler {
				panic(rec)
			}

			// El stack va dentro de la causa, no en un log aparte: así httpx.Error
			// lo registra en la misma línea que el error, y no hay que cruzar dos
			// entradas del log para saber qué pasó.
			//
			// Si el handler ya había escrito parte de la respuesta antes de
			// entrar en pánico, esto provocará un aviso de "superfluous
			// WriteHeader" de net/http. Es inevitable —la cabecera ya salió— y
			// preferible a dejar la petición sin responder.
			cause := fmt.Errorf("pánico: %v\n\n%s", rec, debug.Stack())
			httpx.Error(w, r, errs.Internal(cause))
		}()

		next.ServeHTTP(w, r)
	})
}
