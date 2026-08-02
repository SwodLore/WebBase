package middleware_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SwodLore/web-base/core/middleware"
)

// ─── Timeout ──────────────────────────────────────────────────────────────

func TestTimeoutCancelaElContext(t *testing.T) {
	var errDelHandler error

	h := middleware.Timeout(50 * time.Millisecond)(
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// Un handler que respeta el context: es lo que hacen las consultas
			// a la base de datos y las llamadas HTTP salientes.
			select {
			case <-time.After(2 * time.Second):
				errDelHandler = errors.New("no debería llegar aquí")
			case <-r.Context().Done():
				errDelHandler = r.Context().Err()
			}
		}))

	inicio := time.Now()
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))

	assert.Less(t, time.Since(inicio), time.Second)
	assert.ErrorIs(t, errDelHandler, context.DeadlineExceeded)
}

func TestTimeoutNoMolestaALoRapido(t *testing.T) {
	h := middleware.Timeout(time.Second)(
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))

	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))

	assert.Equal(t, http.StatusOK, w.Code)
}

// Documenta el intercambio elegido: no bufferizamos la respuesta, así que un
// handler que IGNORA el context sigue corriendo hasta terminar. Es el precio de
// no romper el streaming; http.TimeoutHandler daría la garantía a cambio de
// guardar toda la respuesta en memoria.
func TestTimeoutNoInterrumpeAUnHandlerQueIgnoraElContext(t *testing.T) {
	h := middleware.Timeout(10 * time.Millisecond)(
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			time.Sleep(50 * time.Millisecond) // no mira r.Context()
			w.WriteHeader(http.StatusOK)
		}))

	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))

	assert.Equal(t, http.StatusOK, w.Code, "termina igualmente: es el intercambio aceptado")
}

// ─── MaxBodySize ──────────────────────────────────────────────────────────

func TestMaxBodySizeCortaLosCuerposGrandes(t *testing.T) {
	var errDeLectura error

	h := middleware.MaxBodySize(100)(
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, errDeLectura = io.ReadAll(r.Body)
		}))

	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(strings.Repeat("x", 500)))
	h.ServeHTTP(httptest.NewRecorder(), req)

	require.Error(t, errDeLectura)

	var maxErr *http.MaxBytesError
	assert.ErrorAs(t, errDeLectura, &maxErr)
}

func TestMaxBodySizeDejaPasarLosPequeños(t *testing.T) {
	var leido []byte

	h := middleware.MaxBodySize(100)(
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			leido, _ = io.ReadAll(r.Body)
		}))

	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader("hola"))
	h.ServeHTTP(httptest.NewRecorder(), req)

	assert.Equal(t, "hola", string(leido))
}

// Cubre las rutas que httpx.Decode no toca: un GET sin cuerpo no debe romper.
func TestMaxBodySizeConPeticionSinCuerpo(t *testing.T) {
	llamado := false

	h := middleware.MaxBodySize(100)(
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { llamado = true }))

	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))

	assert.True(t, llamado)
}

// ─── SecurityHeaders ──────────────────────────────────────────────────────

func cabeceras(t *testing.T, opts middleware.SecurityOptions) http.Header {
	t.Helper()

	h := middleware.SecurityHeaders(opts)(
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))

	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))

	return w.Header()
}

func TestSecurityHeaders(t *testing.T) {
	h := cabeceras(t, middleware.SecurityOptions{})

	assert.Equal(t, "nosniff", h.Get("X-Content-Type-Options"))
	assert.Equal(t, "DENY", h.Get("X-Frame-Options"))
	assert.Equal(t, "no-referrer", h.Get("Referrer-Policy"))
	assert.Contains(t, h.Get("Content-Security-Policy"), "default-src 'none'")
	assert.Equal(t, "no-store", h.Get("Cache-Control"))
}

// HSTS solo con HTTPS: activarla en un dominio sin certificado válido deja a
// los navegadores negándose a conectar, y no se puede retirar antes de tiempo.
func TestHSTSSoloSiSePide(t *testing.T) {
	sinHSTS := cabeceras(t, middleware.SecurityOptions{})
	assert.Empty(t, sinHSTS.Get("Strict-Transport-Security"))

	conHSTS := cabeceras(t, middleware.SecurityOptions{HSTS: true, HSTSMaxAge: time.Hour})
	assert.Equal(t, "max-age=3600; includeSubDomains", conHSTS.Get("Strict-Transport-Security"))
}

func TestHSTSUsaUnAñoPorDefecto(t *testing.T) {
	h := cabeceras(t, middleware.SecurityOptions{HSTS: true})

	assert.Contains(t, h.Get("Strict-Transport-Security"), "max-age=31536000")
}
