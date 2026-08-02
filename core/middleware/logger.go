// Package middleware reúne los middlewares propios de esta base.
//
// Los que ya resuelve chi de forma razonable (RequestID, RealIP, Recoverer) no
// se reimplementan: se componen en core/router.
package middleware

import (
	"log/slog"
	"net/http"
	"time"

	chimw "github.com/go-chi/chi/v5/middleware"

	"github.com/SwodLore/web-base/core/logger"
)

// RequestLogger deja un *slog.Logger etiquetado con el request ID dentro del
// context de cada petición, y registra una línea cuando la petición termina.
//
// Lo importante no es la línea de log, es el context. Un service tres capas
// más abajo puede hacer logger.From(ctx).Warn(…) y esa línea saldrá
// correlacionada con la petición que la originó, sin que nadie haya tenido que
// arrastrar el logger como parámetro por toda la cadena de llamadas.
//
// Debe ir DESPUÉS de chimw.RequestID en la cadena: lee el ID que aquel genera.
func RequestLogger(base *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()

			l := base.With(slog.String("request_id", chimw.GetReqID(r.Context())))
			ctx := logger.Into(r.Context(), l)

			// http.ResponseWriter no expone lo que se escribió a través de él:
			// una vez llamas a WriteHeader, el código de estado se va por el
			// socket y nadie lo recuerda. WrapResponseWriter lo intercepta al
			// pasar para poder registrarlo después.
			ww := chimw.NewWrapResponseWriter(w, r.ProtoMajor)

			// En defer y no después de ServeHTTP: si el handler entra en pánico,
			// la petición se registra igualmente. El Recoverer va por dentro de
			// este middleware, así que para cuando llegamos aquí el pánico ya se
			// convirtió en un 500 y eso es lo que veremos en ww.Status().
			defer func() {
				status := ww.Status()
				if status == 0 {
					// El handler no escribió nada ni llamó a WriteHeader.
					// net/http enviará un 200 de todos modos.
					status = http.StatusOK
				}

				l.LogAttrs(ctx, levelFor(status), "petición",
					slog.String("method", r.Method),
					slog.String("path", r.URL.Path),
					slog.Int("status", status),
					slog.Int("bytes", ww.BytesWritten()),
					slog.Duration("took", time.Since(start)),
				)
			}()

			// r.WithContext devuelve una copia: http.Request es inmutable por
			// convención. El handler que viene a continuación recibe la copia
			// que lleva el logger dentro.
			next.ServeHTTP(ww, r.WithContext(ctx))
		})
	}
}

// levelFor gradúa la severidad según el resultado.
//
// Sin esto, un 404 rutinario y un 500 real acaban en el mismo nivel: o filtras
// por "error" y no ves los 500 entre el ruido, o miras todo y no filtras nada.
func levelFor(status int) slog.Level {
	switch {
	case status >= 500:
		return slog.LevelError
	case status >= 400:
		return slog.LevelWarn
	default:
		return slog.LevelInfo
	}
}
