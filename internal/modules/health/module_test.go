package health_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SwodLore/web-base/internal/modules/health"
)

// checkerFalso es todo lo que hace falta para sustituir a una base de datos en
// un test. Dos métodos, ocho líneas, cero dependencias.
//
// Ese es el pago de declarar el interface en el consumidor: si Checker lo
// definiera el paquete database con los veinte métodos de un pool, este doble
// tendría que implementarlos todos, y acabaríamos levantando un Postgres para
// probar un endpoint que no toca la base de datos.
type checkerFalso struct {
	nombre string
	err    error
	tarda  time.Duration
}

func (c checkerFalso) Name() string { return c.nombre }

func (c checkerFalso) Check(ctx context.Context) error {
	if c.tarda > 0 {
		select {
		case <-time.After(c.tarda):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return c.err
}

// pedir monta el módulo y ejecuta un GET sobre la ruta indicada.
func pedir(t *testing.T, ruta string, checkers ...health.Checker) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()

	r := chi.NewRouter()
	health.New(checkers...).Mount(r)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, ruta, nil))

	var body map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))

	return w, body
}

// ─── /health: ¿el proceso está vivo? ──────────────────────────────────────

func TestHealthRespondeSiempreOK(t *testing.T) {
	w, body := pedir(t, "/health")

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "ok", body["status"])
}

// Este es el test que protege la distinción entera: /health NO debe mirar los
// componentes. Si lo hiciera, un corte de base de datos de treinta segundos
// haría que el orquestador reiniciara todas las réplicas a la vez, y al volver
// se encontrarían el mismo corte y volverían a reiniciarse.
func TestHealthIgnoraLosComponentesCaidos(t *testing.T) {
	w, body := pedir(t, "/health",
		checkerFalso{nombre: "database", err: errors.New("connection refused")},
	)

	assert.Equal(t, http.StatusOK, w.Code, "un componente caído no debe provocar un reinicio")
	assert.Equal(t, "ok", body["status"])
	assert.NotContains(t, body, "checks")
}

// Tampoco debe poder quedarse colgado: es lo que decide si te reinician.
func TestHealthNoDependeDeComponentesLentos(t *testing.T) {
	inicio := time.Now()

	w, _ := pedir(t, "/health",
		checkerFalso{nombre: "database", tarda: 30 * time.Second},
	)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Less(t, time.Since(inicio), time.Second, "no debería esperar a nadie")
}

// ─── /ready: ¿puede atender peticiones? ───────────────────────────────────

func TestReadySinComprobaciones(t *testing.T) {
	w, body := pedir(t, "/ready")

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "ok", body["status"])
}

func TestReadyConTodoOperativo(t *testing.T) {
	w, body := pedir(t, "/ready",
		checkerFalso{nombre: "database"},
		checkerFalso{nombre: "redis"},
	)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "ok", body["status"])

	checks := body["checks"].(map[string]any)
	assert.Equal(t, "ok", checks["database"].(map[string]any)["status"])
	assert.Equal(t, "ok", checks["redis"].(map[string]any)["status"])
}

func TestReadyDegradadoDevuelve503(t *testing.T) {
	w, body := pedir(t, "/ready",
		checkerFalso{nombre: "database", err: errors.New("connection refused")},
		checkerFalso{nombre: "redis"},
	)

	// 503 y no 500: el servicio no está roto, está temporalmente incapaz de
	// atender. Es lo que un balanceador interpreta como "sácame de rotación".
	assert.Equal(t, http.StatusServiceUnavailable, w.Code)
	assert.Equal(t, "degraded", body["status"])

	checks := body["checks"].(map[string]any)
	assert.Equal(t, "error", checks["database"].(map[string]any)["status"])
	// Un componente caído no arrastra al resto en el informe.
	assert.Equal(t, "ok", checks["redis"].(map[string]any)["status"])
}

// La misma frontera que impone core/errs: el motivo del fallo se registra en el
// servidor, no se publica. Estas rutas suelen estar expuestas sin autenticar.
func TestReadyNoFiltraElMotivoDelFallo(t *testing.T) {
	w, _ := pedir(t, "/ready",
		checkerFalso{nombre: "database", err: errors.New("dial tcp 10.0.3.14:5432: connection refused")},
	)

	assert.NotContains(t, w.Body.String(), "10.0.3.14")
	assert.NotContains(t, w.Body.String(), "connection refused")
}

// Las comprobaciones corren en paralelo: tres de 100 ms deben tardar ~100 ms,
// no 300. En serie, sumar tiempos hace saltar el plazo por acumulación.
func TestReadyEjecutaLasComprobacionesEnParalelo(t *testing.T) {
	inicio := time.Now()

	w, _ := pedir(t, "/ready",
		checkerFalso{nombre: "a", tarda: 100 * time.Millisecond},
		checkerFalso{nombre: "b", tarda: 100 * time.Millisecond},
		checkerFalso{nombre: "c", tarda: 100 * time.Millisecond},
	)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Less(t, time.Since(inicio), 250*time.Millisecond,
		"las comprobaciones deberían solaparse, no sumarse")
}

func TestReadyNoSeQuedaColgadaSiUnaComprobacionNoResponde(t *testing.T) {
	inicio := time.Now()

	w, body := pedir(t, "/ready",
		checkerFalso{nombre: "database", tarda: 30 * time.Second},
	)

	assert.Less(t, time.Since(inicio), 5*time.Second, "el plazo debería cortar la espera")
	assert.Equal(t, http.StatusServiceUnavailable, w.Code)
	assert.Equal(t, "degraded", body["status"])
}
