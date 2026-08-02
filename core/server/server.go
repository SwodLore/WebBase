// Package server arranca el servidor HTTP y lo apaga sin cortar peticiones a
// medias.
package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"
)

// Config son los parámetros del servidor HTTP.
//
// Es un tipo propio y no internal/config.HTTPConfig a propósito: core no debe
// conocer la configuración de la aplicación. Así este paquete sigue siendo
// utilizable el día que lo extraigas a su propio módulo, y la traducción entre
// ambos ocurre en un único sitio (main.go).
type Config struct {
	Addr string

	// ReadTimeout y WriteTimeout acotan cuánto puede tardar un cliente lento en
	// enviar su petición o en recibir la respuesta. Sin ellos, una conexión
	// maliciosa que envía un byte por minuto ocupa un descriptor de fichero
	// indefinidamente (el ataque Slowloris).
	ReadTimeout  time.Duration
	WriteTimeout time.Duration

	// IdleTimeout cierra las conexiones keep-alive ociosas.
	IdleTimeout time.Duration

	// ShutdownTimeout es lo máximo que esperamos a que terminen las peticiones
	// en curso durante el apagado.
	ShutdownTimeout time.Duration
}

// Server envuelve un http.Server con el ciclo de vida ya resuelto.
type Server struct {
	http     *http.Server
	log      *slog.Logger
	shutdown time.Duration
}

// New construye el servidor. No abre ningún puerto todavía; eso lo hace Run.
func New(cfg Config, h http.Handler, log *slog.Logger) *Server {
	return &Server{
		http: &http.Server{
			Addr:         cfg.Addr,
			Handler:      h,
			ReadTimeout:  cfg.ReadTimeout,
			WriteTimeout: cfg.WriteTimeout,
			IdleTimeout:  cfg.IdleTimeout,
		},
		log:      log,
		shutdown: cfg.ShutdownTimeout,
	}
}

// Run arranca el servidor y bloquea hasta que ctx se cancela o el servidor falla.
//
// Cuando ctx se cancela —un Ctrl+C, o el SIGTERM que Docker y Kubernetes envían
// al desplegar— no cortamos en seco. Shutdown deja de aceptar conexiones nuevas
// y espera a que terminen las que ya estaban en vuelo. Sin esto, cada
// despliegue devuelve errores de conexión a los usuarios que justo en ese
// momento estaban esperando respuesta.
//
// La espera es finita a propósito: si una petición se queda colgada, el proceso
// debe morir igualmente. Si no lo hace, el orquestador acabará matándolo con
// SIGKILL, que es exactamente el corte en seco que queríamos evitar.
func (s *Server) Run(ctx context.Context) error {
	// Buffer de 1: si nadie llega a leer el canal, la goroutine escribe y
	// termina en vez de quedarse bloqueada para siempre.
	errCh := make(chan error, 1)

	go func() {
		s.log.Info("servidor escuchando", slog.String("addr", s.http.Addr))

		err := s.http.ListenAndServe()

		// ErrServerClosed no es un fallo: es lo que ListenAndServe devuelve
		// cuando alguien llama a Shutdown. Es el final feliz.
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}
		errCh <- err
	}()

	select {
	case err := <-errCh:
		// El servidor murió por su cuenta: puerto ocupado, permisos, etc.
		return err
	case <-ctx.Done():
		s.log.Info("señal recibida, apagando", slog.Duration("timeout", s.shutdown))
	}

	// context.Background() y no ctx: ctx ya está cancelado —es justo lo que nos
	// ha traído hasta aquí— y pasarlo abortaría el apagado en el mismo instante
	// en que empieza.
	shutdownCtx, cancel := context.WithTimeout(context.Background(), s.shutdown)
	defer cancel()

	if err := s.http.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("server: apagado forzoso tras %s: %w", s.shutdown, err)
	}

	s.log.Info("servidor detenido limpiamente")

	// Recogemos lo que devolvió ListenAndServe para no dejar la goroutine viva.
	return <-errCh
}
