package container

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SwodLore/web-base/core/database/dbtest"
	"github.com/SwodLore/web-base/internal/config"
)

// Este test vive en el paquete container, no en container_test, porque
// comprueba el mecanismo interno de cierre (onClose, closers). Es la excepción
// que justifica saltarse la caja negra: el orden de liberación de recursos es
// una garantía del paquete, no un detalle.

func loggerSilencioso() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func configMinima() *config.Config {
	return &config.Config{
		Env:      "test",
		LogLevel: "error",
		HTTP: config.HTTPConfig{
			Host:        "http://localhost",
			Port:        "8080",
			CORSOrigins: []string{"*"},
		},
		DB: config.DBConfig{
			Host:     env("TEST_DB_HOST", "localhost"),
			Port:     env("TEST_DB_PORT", "5432"),
			User:     env("TEST_DB_USER", "webbase"),
			Password: env("TEST_DB_PASSWORD", "root1234"),
			// La base de este paquete, no la genérica: los paquetes de test
			// corren en paralelo y compartir base los hace interferir.
			Name:         dbtest.Name(),
			SSLMode:      "disable",
			MaxOpenConns: 5,
			MaxIdleConns: 2,
			AutoMigrate:  true,
		},
		Security: config.SecurityConfig{
			BcryptCost: 4,
			// El container construye el emisor de JWT, que se niega a arrancar
			// con una clave corta. Es justo lo que queremos en producción.
			JWTSecret:      strings.Repeat("clave-de-pruebas", 4),
			JWTIssuer:      "test",
			AccessTokenTTL: time.Hour,
		},
	}
}

// Este test arranca la aplicación de verdad: conecta con Postgres, aplica las
// migraciones y sirve una petición. Es el que detectaría un cableado roto que
// los tests unitarios de cada pieza no ven.
func TestNewConstruyeLaAplicacionCompleta(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	app, err := New(ctx, configMinima(), loggerSilencioso())
	if err != nil {
		t.Skipf("sin base de datos de pruebas disponible (%v)", err)
	}
	defer app.Close()

	w := httptest.NewRecorder()
	app.Handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/health", nil))

	assert.Equal(t, http.StatusOK, w.Code)
	// El pool ya está cableado como Checker: /health lo comprueba de verdad.
	assert.Contains(t, w.Body.String(), `"database"`)
}

// Si la base de datos no responde, New debe fallar en vez de devolver una
// aplicación a medias que solo se rompería en la primera petición.
func TestNewFallaSiLaBaseDeDatosNoResponde(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	cfg := configMinima()
	cfg.DB.Port = "1" // puerto donde no hay nada escuchando

	app, err := New(ctx, cfg, loggerSilencioso())

	require.Error(t, err)
	assert.Nil(t, app)
}

// El orden inverso no es un capricho: si la caché se construyó sobre la
// conexión a la base de datos, cerrar la base de datos primero deja a la caché
// cerrando sobre algo que ya no existe.
func TestCloseLiberaEnOrdenInverso(t *testing.T) {
	c := &Container{log: loggerSilencioso()}

	var orden []string
	c.onClose("primero", func() error { orden = append(orden, "primero"); return nil })
	c.onClose("segundo", func() error { orden = append(orden, "segundo"); return nil })
	c.onClose("tercero", func() error { orden = append(orden, "tercero"); return nil })

	require.NoError(t, c.Close())
	assert.Equal(t, []string{"tercero", "segundo", "primero"}, orden)
}

// Un error cerrando la caché no debe impedir que se cierre la base de datos.
func TestCloseNoSeDetieneEnElPrimerFallo(t *testing.T) {
	c := &Container{log: loggerSilencioso()}

	cerrados := 0
	fallo := errors.New("no se pudo cerrar")

	c.onClose("a", func() error { cerrados++; return nil })
	c.onClose("b", func() error { cerrados++; return fallo })
	c.onClose("c", func() error { cerrados++; return nil })

	err := c.Close()

	assert.Equal(t, 3, cerrados, "los tres deberían haberse intentado")
	require.Error(t, err)
	assert.ErrorIs(t, err, fallo, "errors.Join conserva cada error original")
}

func TestCloseSinRecursosNoDevuelveError(t *testing.T) {
	c := &Container{log: loggerSilencioso()}
	assert.NoError(t, c.Close())
}

// fail es la red de seguridad del constructor: si New se rompe a mitad, quien
// llama recibe nil y no tendría forma de cerrar lo que sí llegó a abrirse.
func TestFailLiberaLoQueYaSeHabiaAbierto(t *testing.T) {
	c := &Container{log: loggerSilencioso()}

	cerrado := false
	c.onClose("base de datos", func() error { cerrado = true; return nil })

	roto := errors.New("falló la migración")
	app, err := c.fail(roto)

	assert.Nil(t, app)
	assert.ErrorIs(t, err, roto)
	assert.True(t, cerrado, "el recurso ya abierto debería haberse cerrado")
}
