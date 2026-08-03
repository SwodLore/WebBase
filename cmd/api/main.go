// Command api es el servidor HTTP de la aplicación.
//
// Los comentarios de aquí abajo NO son decorativos: swaggo los lee para generar
// la especificación OpenAPI. Se regenera con `make docs`.
//
//	@title			WebBase API
//	@version		1.0
//	@description	API de ejemplo construida sobre la base WebBase.
//	@description	Todos los errores comparten la misma forma:
//	@description	`{"error":{"code":"…","message":"…","fields":[…],"request_id":"…"}}`
//
//	@license.name	MIT
//
//	@host		localhost:8080
//	@BasePath	/
//
//	@securityDefinitions.apikey	BearerAuth
//	@in							header
//	@name						Authorization
//	@description				Token de acceso obtenido en /api/v1/auth/login. Formato: `Bearer <token>`
package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/SwodLore/web-base/core/logger"
	"github.com/SwodLore/web-base/core/server"
	"github.com/SwodLore/web-base/internal/config"
	"github.com/SwodLore/web-base/internal/container"
)

// startupTimeout acota la construcción de la aplicación: conectar con la base
// de datos y aplicar migraciones. Generoso porque una migración sobre una tabla
// grande tarda, pero finito.
const startupTimeout = 60 * time.Second

func main() {
	if err := run(); err != nil {
		slog.Error("arranque fallido", slog.Any("error", err))
		os.Exit(1)
	}
}

// run existe para poder devolver un error en lugar de llamar a log.Fatal.
//
// log.Fatal llama a os.Exit, y os.Exit no ejecuta los defer. Hoy eso da
// igual; a partir de la fase 4, con un defer que cierra el pool de la base de
// datos, deja de darlo. Un único os.Exit en todo el programa, y está arriba.
func run() error {
	cfg, err := config.Load(".env")
	if err != nil {
		return err
	}

	log := logger.New(logger.Options{
		Level: cfg.LogLevel,
		JSON:  cfg.IsProduction(),
	})

	// En producción falla si no hay JWT_SECRET; en desarrollo genera una y
	// avisa. El aviso no es decorativo: con una clave efímera, cada reinicio
	// invalida todas las sesiones abiertas.
	generada, err := cfg.EnsureJWTSecret()
	if err != nil {
		return err
	}
	if generada {
		log.Warn("JWT_SECRET no configurado: se ha generado uno temporal; " +
			"las sesiones no sobrevivirán al reinicio")
	}

	// NotifyContext cancela ctx al primer Ctrl+C o SIGTERM, y eso es lo que
	// dispara el apagado ordenado dentro de server.Run.
	//
	// El stop() diferido restaura el comportamiento normal de la señal: si el
	// apagado se atasca, un segundo Ctrl+C ya no lo intercepta nadie y mata el
	// proceso. Es la salida de emergencia.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// El arranque tiene su propio plazo. Sin él, un Postgres que no responde
	// deja el proceso colgado indefinidamente en "arrancando": ni sirve
	// peticiones ni falla, así que el orquestador tampoco lo reinicia.
	//
	// Cuelga de ctx, así que un Ctrl+C durante el arranque también lo aborta.
	startupCtx, cancelStartup := context.WithTimeout(ctx, startupTimeout)
	defer cancelStartup()

	// Aquí se construye la aplicación entera. Qué contiene y en qué orden se
	// arma está en internal/container, que es el índice real del proyecto.
	app, err := container.New(startupCtx, cfg, log)
	if err != nil {
		return err
	}

	// Este defer es la razón por la que run devuelve un error en vez de llamar
	// a log.Fatal: os.Exit no ejecuta los defer, y a partir de la fase 4 esto
	// cierra el pool de la base de datos.
	//
	// Se declara DESPUÉS de stop() para que se ejecute ANTES: los defer salen
	// en LIFO, y los recursos deben liberarse mientras las señales siguen
	// interceptadas.
	defer func() {
		if err := app.Close(); err != nil {
			log.Error("error al liberar recursos", slog.Any("error", err))
		}
	}()

	log.Info("api lista",
		slog.String("env", cfg.Env),
		slog.String("url", cfg.PublicURL()),
	)

	return server.New(server.Config{
		Addr:            cfg.HTTP.Addr(),
		ReadTimeout:     cfg.HTTP.ReadTimeout,
		WriteTimeout:    cfg.HTTP.WriteTimeout,
		IdleTimeout:     cfg.HTTP.IdleTimeout,
		ShutdownTimeout: cfg.HTTP.ShutdownTimeout,
	}, app.Handler, log).Run(ctx)
}
