package middleware_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SwodLore/web-base/core/middleware"
)

func TestRecovererConviertePanicoEn500JSON(t *testing.T) {
	h := middleware.Recoverer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var m map[string]string
		m["boom"] = "esto revienta" // escribir en un map nil provoca pánico
	}))

	w := httptest.NewRecorder()
	// Que esto no haga estallar el test ya es media prueba: sin el middleware,
	// el pánico subiría hasta net/http y tumbaría la conexión.
	require.NotPanics(t, func() {
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))
	})

	assert.Equal(t, http.StatusInternalServerError, w.Code)
	assert.Contains(t, w.Header().Get("Content-Type"), "application/json")

	var body map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))

	payload := body["error"].(map[string]any)
	assert.Equal(t, "internal_error", payload["code"])

	// El mensaje del pánico y el stack trace se quedan en el log del servidor.
	// Al cliente solo le llega el texto genérico.
	assert.Equal(t, "error interno del servidor", payload["message"])
	assert.NotContains(t, w.Body.String(), "nil map")
	assert.NotContains(t, w.Body.String(), "goroutine")
}

// http.ErrAbortHandler es el pánico que net/http usa para decir "corta la
// conexión sin registrar nada". Atraparlo rompería ese contrato.
func TestRecovererRelanzaErrAbortHandler(t *testing.T) {
	h := middleware.Recoverer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		panic(http.ErrAbortHandler)
	}))

	assert.PanicsWithValue(t, http.ErrAbortHandler, func() {
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
	})
}
