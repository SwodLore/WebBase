package middleware_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SwodLore/web-base/core/identity"
	"github.com/SwodLore/web-base/core/middleware"
	"github.com/SwodLore/web-base/core/ratelimit"
)

func uuidDePrueba(t *testing.T) uuid.UUID {
	t.Helper()
	id, err := uuid.NewV7()
	require.NoError(t, err)
	return id
}

func limitado(l middleware.Limiter, key middleware.KeyFunc) http.Handler {
	return middleware.RateLimit(l, key)(
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))
}

func pedirDesde(t *testing.T, h http.Handler, ip string) *httptest.ResponseRecorder {
	t.Helper()

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = ip + ":54321"

	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

func TestRateLimitDejaPasarDentroDeLaCuota(t *testing.T) {
	l := ratelimit.New(60, 3, time.Minute)
	defer l.Close()

	h := limitado(l, middleware.ByIP)

	for i := range 3 {
		assert.Equal(t, http.StatusOK, pedirDesde(t, h, "10.0.0.1").Code, "petición %d", i+1)
	}
}

func TestRateLimitDevuelve429AlPasarse(t *testing.T) {
	l := ratelimit.New(60, 1, time.Minute)
	defer l.Close()

	h := limitado(l, middleware.ByIP)

	require.Equal(t, http.StatusOK, pedirDesde(t, h, "10.0.0.1").Code)

	w := pedirDesde(t, h, "10.0.0.1")
	assert.Equal(t, http.StatusTooManyRequests, w.Code)

	var body map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	assert.Equal(t, "too_many_requests", body["error"].(map[string]any)["code"])
}

// Sin Retry-After, un cliente educado reintenta a ciegas y en bucle.
func TestRateLimitEnviaRetryAfter(t *testing.T) {
	l := ratelimit.New(60, 1, time.Minute)
	defer l.Close()

	h := limitado(l, middleware.ByIP)
	pedirDesde(t, h, "10.0.0.1")

	w := pedirDesde(t, h, "10.0.0.1")

	segundos, err := strconv.Atoi(w.Header().Get("Retry-After"))
	require.NoError(t, err)
	// Redondeado hacia arriba y mínimo 1: hacia abajo, un cliente obediente
	// reintentaría justo antes de tiempo y se llevaría otro 429.
	assert.GreaterOrEqual(t, segundos, 1)
}

// El puerto de origen cambia en cada conexión: si formara parte de la clave,
// cada petición tendría cubo nuevo y el límite no limitaría nada.
func TestByIPIgnoraElPuerto(t *testing.T) {
	l := ratelimit.New(60, 1, time.Minute)
	defer l.Close()

	h := limitado(l, middleware.ByIP)

	req1 := httptest.NewRequest(http.MethodGet, "/", nil)
	req1.RemoteAddr = "10.0.0.1:11111"
	w1 := httptest.NewRecorder()
	h.ServeHTTP(w1, req1)
	require.Equal(t, http.StatusOK, w1.Code)

	req2 := httptest.NewRequest(http.MethodGet, "/", nil)
	req2.RemoteAddr = "10.0.0.1:22222" // misma IP, otro puerto
	w2 := httptest.NewRecorder()
	h.ServeHTTP(w2, req2)

	assert.Equal(t, http.StatusTooManyRequests, w2.Code, "debería contar como el mismo cliente")
}

func TestElLimiteEsPorCliente(t *testing.T) {
	l := ratelimit.New(60, 1, time.Minute)
	defer l.Close()

	h := limitado(l, middleware.ByIP)

	require.Equal(t, http.StatusOK, pedirDesde(t, h, "10.0.0.1").Code)
	require.Equal(t, http.StatusTooManyRequests, pedirDesde(t, h, "10.0.0.1").Code)

	assert.Equal(t, http.StatusOK, pedirDesde(t, h, "10.0.0.2").Code,
		"el abuso de uno no debe afectar a otro")
}

// ByUser evita que un usuario con varios dispositivos se penalice a sí mismo, y
// que quien comparte IP con él pague por ello.
func TestByUserUsaLaIdentidadCuandoLaHay(t *testing.T) {
	l := ratelimit.New(60, 1, time.Minute)
	defer l.Close()

	h := limitado(l, middleware.ByUser)

	id := identity.Identity{UserID: uuidDePrueba(t), Role: "user"}

	// Mismo usuario, IPs distintas: comparten cuota.
	req1 := httptest.NewRequest(http.MethodGet, "/", nil)
	req1.RemoteAddr = "10.0.0.1:1111"
	w1 := httptest.NewRecorder()
	h.ServeHTTP(w1, req1.WithContext(identity.Into(req1.Context(), id)))
	require.Equal(t, http.StatusOK, w1.Code)

	req2 := httptest.NewRequest(http.MethodGet, "/", nil)
	req2.RemoteAddr = "10.0.0.99:2222"
	w2 := httptest.NewRecorder()
	h.ServeHTTP(w2, req2.WithContext(identity.Into(req2.Context(), id)))

	assert.Equal(t, http.StatusTooManyRequests, w2.Code, "es el mismo usuario")
}

func TestByUserCaeEnLaIPSinSesion(t *testing.T) {
	l := ratelimit.New(60, 1, time.Minute)
	defer l.Close()

	h := limitado(l, middleware.ByUser)

	require.Equal(t, http.StatusOK, pedirDesde(t, h, "10.0.0.1").Code)
	assert.Equal(t, http.StatusTooManyRequests, pedirDesde(t, h, "10.0.0.1").Code)
	assert.Equal(t, http.StatusOK, pedirDesde(t, h, "10.0.0.2").Code)
}
