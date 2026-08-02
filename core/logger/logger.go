// Package logger construye el logger de la aplicación y lo transporta dentro
// del context de cada petición.
package logger

import (
	"context"
	"log/slog"
	"os"
	"strings"
)

// Options configura el logger raíz.
type Options struct {
	// Level: debug | info | warn | error. Cualquier otro valor cae en info.
	Level string
	// JSON activa la salida estructurada. Actívalo en producción.
	JSON bool
}

// New construye el logger raíz de la aplicación.
//
// En producción escribe JSON, que es lo que los agregadores (Loki, Datadog,
// CloudWatch) saben indexar y consultar. En desarrollo escribe texto plano,
// que es lo que sabes leer tú.
//
// Devolvemos un *slog.Logger explícito en vez de llamar a slog.SetDefault y
// usar slog.Info por todas partes: un logger que se pasa como dependencia se
// puede sustituir en un test; una variable global, no.
func New(opts Options) *slog.Logger {
	handlerOpts := &slog.HandlerOptions{Level: parseLevel(opts.Level)}

	var h slog.Handler
	if opts.JSON {
		h = slog.NewJSONHandler(os.Stdout, handlerOpts)
	} else {
		h = slog.NewTextHandler(os.Stdout, handlerOpts)
	}

	return slog.New(h)
}

func parseLevel(s string) slog.Level {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "debug":
		return slog.LevelDebug
	case "warn", "warning":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

// ctxKey es el tipo de la clave con la que guardamos el logger en el context.
//
// Es un tipo propio y sin exportar, no un string. Si usáramos la cadena
// "logger", cualquier otro paquete que guardara algo bajo esa misma cadena
// pisaría nuestro valor sin que nadie se entere. Con un tipo privado, la clave
// es literalmente inaccesible desde fuera de este paquete. Es struct{} vacío
// porque no necesita contener nada: basta con que sea única.
type ctxKey struct{}

// Into devuelve una copia de ctx que lleva l dentro.
func Into(ctx context.Context, l *slog.Logger) context.Context {
	return context.WithValue(ctx, ctxKey{}, l)
}

// From recupera el logger de la petición.
//
// Nunca devuelve nil: si no hay logger en el context (por ejemplo en un test
// que llama a un service directamente, sin pasar por HTTP) cae en el logger
// por defecto. Un logger ausente no debe tumbar el proceso con un nil pointer.
func From(ctx context.Context) *slog.Logger {
	l, _ := FromContext(ctx)
	return l
}

// FromContext devuelve el logger del context e indica si de verdad había uno.
//
// La diferencia con From importa cuando tienes un logger propio mejor que el
// global: sin el booleano no puedes distinguir "el context traía un logger" de
// "From me ha devuelto slog.Default() porque no había ninguno", y acabarías
// escribiendo por el logger por defecto sin enterarte.
//
// Es justo lo que le pasa al adaptador de GORM con las migraciones y las tareas
// de fondo, que no vienen de ninguna petición HTTP.
func FromContext(ctx context.Context) (*slog.Logger, bool) {
	if l, ok := ctx.Value(ctxKey{}).(*slog.Logger); ok && l != nil {
		return l, true
	}
	return slog.Default(), false
}
