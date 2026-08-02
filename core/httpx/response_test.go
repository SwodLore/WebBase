package httpx_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SwodLore/web-base/core/errs"
	"github.com/SwodLore/web-base/core/httpx"
)

// responderError ejecuta httpx.Error y devuelve el status y el cuerpo ya parseado.
func responderError(t *testing.T, err error) (int, map[string]any) {
	t.Helper()

	w := httptest.NewRecorder()
	httpx.Error(w, httptest.NewRequest(http.MethodGet, "/", nil), err)

	var body map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))

	return w.Code, body
}

func TestErrorMapeaCategoriasAStatus(t *testing.T) {
	casos := []struct {
		err    error
		status int
		code   string
	}{
		{errs.NotFound("usuario"), http.StatusNotFound, "not_found"},
		{errs.Conflict("el correo ya existe"), http.StatusConflict, "conflict"},
		{errs.Unauthorized("token inválido"), http.StatusUnauthorized, "unauthorized"},
		{errs.Forbidden("no eres el dueño"), http.StatusForbidden, "forbidden"},
		{errs.BadRequest("parámetro ilegible"), http.StatusBadRequest, "bad_request"},
		{errs.Validation(errs.Field{Field: "email", Message: "es obligatorio"}), http.StatusUnprocessableEntity, "validation_error"},
	}

	for _, c := range casos {
		t.Run(c.code, func(t *testing.T) {
			status, body := responderError(t, c.err)

			assert.Equal(t, c.status, status)
			assert.Equal(t, c.code, body["error"].(map[string]any)["code"])
		})
	}
}

// Este es el test que protege la frontera de seguridad: un error que no es de
// dominio nunca debe llegar al cliente con su texto original.
func TestErrorNoFiltraLaCausaInterna(t *testing.T) {
	secreto := errors.New("dial tcp 10.0.3.14:5432: connection refused")

	status, body := responderError(t, secreto)

	require.Equal(t, http.StatusInternalServerError, status)

	payload := body["error"].(map[string]any)
	assert.Equal(t, "internal_error", payload["code"])
	assert.Equal(t, "error interno del servidor", payload["message"])
	assert.NotContains(t, payload["message"], "10.0.3.14")

	// Pero la causa sigue disponible en el servidor, para el log.
	assert.ErrorIs(t, errs.From(secreto), secreto)
}

func TestErrorConservaLaCausaEnvuelta(t *testing.T) {
	raiz := errors.New("violación de unicidad")
	err := errs.Conflict("el correo ya está registrado").Wrap(raiz)

	status, body := responderError(t, err)

	assert.Equal(t, http.StatusConflict, status)
	// El cliente ve el mensaje público, no la causa.
	assert.Equal(t, "el correo ya está registrado", body["error"].(map[string]any)["message"])
	// errors.Is atraviesa el envoltorio gracias a Unwrap.
	assert.ErrorIs(t, err, raiz)
}

func TestErrorIncluyeLosCamposDeValidacion(t *testing.T) {
	err := errs.Validation(
		errs.Field{Field: "email", Message: "es obligatorio"},
		errs.Field{Field: "password", Message: "debe tener al menos 8 caracteres"},
	)

	_, body := responderError(t, err)

	fields := body["error"].(map[string]any)["fields"].([]any)
	require.Len(t, fields, 2)
	assert.Equal(t, "email", fields[0].(map[string]any)["field"])
}

func TestIsKind(t *testing.T) {
	err := errs.NotFound("usuario")

	assert.True(t, errs.IsKind(err, errs.KindNotFound))
	assert.False(t, errs.IsKind(err, errs.KindConflict))
	assert.False(t, errs.IsKind(errors.New("cualquier cosa"), errs.KindNotFound))
}

func TestPaginatedCalculaLosMetadatos(t *testing.T) {
	w := httptest.NewRecorder()
	httpx.Paginated(w, []string{"a", "b"}, httpx.Pagination{Page: 2, PerPage: 20}, 45)

	var body httpx.List[string]
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))

	assert.Equal(t, 2, body.Meta.Page)
	assert.Equal(t, int64(45), body.Meta.Total)
	// 45 registros de 20 en 20 son 3 páginas, no 2: la división redondea hacia arriba.
	assert.Equal(t, 3, body.Meta.TotalPages)
}

// Un slice nil se serializa como null, y un frontend que haga data.map(…)
// sobre null revienta. Debe salir como [].
func TestPaginatedDevuelveListaVaciaNoNull(t *testing.T) {
	w := httptest.NewRecorder()

	// El parámetro de tipo va explícito porque de un nil pelado no se puede
	// inferir. En código real nunca hace falta: el slice viene de un repositorio
	// y ya tiene tipo.
	httpx.Paginated[string](w, nil, httpx.Pagination{Page: 1, PerPage: 20}, 0)

	assert.Contains(t, w.Body.String(), `"data":[]`)
	assert.NotContains(t, w.Body.String(), `"data":null`)
}
