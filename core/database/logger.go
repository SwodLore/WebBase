package database

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"

	"github.com/SwodLore/web-base/core/logger"
)

// gormLogger conecta el logger de GORM con el nuestro.
//
// Por defecto GORM escribe en os.Stdout con su propio formato de texto, al
// margen de slog. El resultado es un log a dos voces: tus líneas en JSON con su
// request_id, y las de GORM en texto plano sin forma de saber a qué petición
// pertenecen. Este adaptador las mete en el mismo cauce.
type gormLogger struct {
	base          *slog.Logger
	level         gormlogger.LogLevel
	slowThreshold time.Duration
}

// newGormLogger construye el adaptador.
//
// logQueries decide si se registra cada consulta o solo las lentas y las que
// fallan. En desarrollo ver todo el SQL es la mejor forma de entender qué hace
// GORM por debajo; en producción es ruido caro.
func newGormLogger(base *slog.Logger, slowThreshold time.Duration, logQueries bool) gormlogger.Interface {
	level := gormlogger.Warn
	if logQueries {
		level = gormlogger.Info
	}

	return &gormLogger{
		base:          base,
		level:         level,
		slowThreshold: slowThreshold,
	}
}

func (l *gormLogger) LogMode(level gormlogger.LogLevel) gormlogger.Interface {
	// Devuelve una copia, no muta el receptor: GORM llama a LogMode para
	// obtener una vista con otro nivel, y mutar aquí cambiaría el nivel de
	// todos los que comparten este logger.
	clone := *l
	clone.level = level
	return &clone
}

// from recupera el logger de la petición, para que las líneas de SQL salgan con
// el mismo request_id que el resto.
//
// Se usa FromContext y no From porque hace falta distinguir los dos casos: si
// la consulta no viene de una petición HTTP —una migración, una tarea de
// fondo— From devolvería slog.Default(), que no es el logger que configuró la
// aplicación. En ese caso queremos el nuestro.
func (l *gormLogger) from(ctx context.Context) *slog.Logger {
	if lg, ok := logger.FromContext(ctx); ok {
		return lg
	}
	return l.base
}

func (l *gormLogger) Info(ctx context.Context, msg string, args ...any) {
	if l.level >= gormlogger.Info {
		l.from(ctx).Info(msg, slog.Any("args", args))
	}
}

func (l *gormLogger) Warn(ctx context.Context, msg string, args ...any) {
	if l.level >= gormlogger.Warn {
		l.from(ctx).Warn(msg, slog.Any("args", args))
	}
}

func (l *gormLogger) Error(ctx context.Context, msg string, args ...any) {
	if l.level >= gormlogger.Error {
		l.from(ctx).Error(msg, slog.Any("args", args))
	}
}

// Trace es el método que de verdad importa: GORM lo llama después de CADA
// consulta con el SQL, su duración, las filas afectadas y el error si lo hubo.
func (l *gormLogger) Trace(ctx context.Context, begin time.Time, fc func() (string, int64), err error) {
	if l.level <= gormlogger.Silent {
		return
	}

	elapsed := time.Since(begin)

	// fc() construye la cadena SQL, y eso cuesta. Por eso GORM la pasa como
	// función en vez de como string: solo se paga si vamos a registrarla.
	// Llámala una sola vez y dentro de la rama que corresponda.

	switch {
	// ErrRecordNotFound es la mayor fuente de ruido de cualquier log de GORM.
	// No es un error: es la respuesta normal a "búscame el usuario con este
	// correo" cuando no existe, algo que pasa en cada registro. Al nivel de
	// error taparía los fallos de verdad.
	case err != nil && !errors.Is(err, gorm.ErrRecordNotFound):
		sql, rows := fc()
		l.from(ctx).Error("consulta fallida",
			slog.String("sql", sql),
			slog.Int64("rows", rows),
			slog.Duration("took", elapsed),
			slog.Any("error", err),
		)

	case l.slowThreshold > 0 && elapsed > l.slowThreshold:
		sql, rows := fc()
		// Una consulta lenta casi siempre es un índice que falta o un N+1.
		// Que salga sola en el log al nivel WARN es la forma barata de
		// encontrarlas antes de que lo haga un usuario.
		l.from(ctx).Warn("consulta lenta",
			slog.String("sql", sql),
			slog.Int64("rows", rows),
			slog.Duration("took", elapsed),
			slog.Duration("threshold", l.slowThreshold),
		)

	case l.level >= gormlogger.Info:
		sql, rows := fc()
		l.from(ctx).Debug("consulta",
			slog.String("sql", sql),
			slog.Int64("rows", rows),
			slog.Duration("took", elapsed),
		)
	}
}
