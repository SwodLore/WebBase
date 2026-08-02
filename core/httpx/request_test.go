package httpx_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SwodLore/web-base/core/errs"
	"github.com/SwodLore/web-base/core/httpx"
)

type createUser struct {
	Email    string `json:"email"    validate:"required,email"`
	Password string `json:"password" validate:"required,min=8"`
	Age      int    `json:"age"      validate:"omitempty,gte=18"`
}

func postJSON(body string) *http.Request {
	r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	return r
}

func TestDecodeValido(t *testing.T) {
	dto, err := httpx.Decode[createUser](postJSON(`{"email":"a@b.com","password":"secreto123","age":30}`))

	require.NoError(t, err)
	assert.Equal(t, "a@b.com", dto.Email)
	assert.Equal(t, 30, dto.Age)
}

// Cada caso comprueba las dos cosas que importan: que el status es el correcto
// y que el cliente recibe información suficiente para corregirse.
func TestDecodeErrores(t *testing.T) {
	casos := []struct {
		nombre        string
		body          string
		status        int
		campoConFallo string // "" si el error no es por campo
	}{
		{
			nombre:        "falta un campo obligatorio",
			body:          `{"email":"a@b.com"}`,
			status:        http.StatusUnprocessableEntity,
			campoConFallo: "password",
		},
		{
			nombre:        "el correo no es válido",
			body:          `{"email":"no-es-correo","password":"secreto123"}`,
			status:        http.StatusUnprocessableEntity,
			campoConFallo: "email",
		},
		{
			nombre:        "la contraseña es demasiado corta",
			body:          `{"email":"a@b.com","password":"corta"}`,
			status:        http.StatusUnprocessableEntity,
			campoConFallo: "password",
		},
		{
			// El caso que justifica DisallowUnknownFields: sin él, esto crearía
			// un usuario sin contraseña y sin una sola queja.
			nombre:        "campo desconocido (una errata del frontend)",
			body:          `{"email":"a@b.com","passwrod":"secreto123"}`,
			status:        http.StatusUnprocessableEntity,
			campoConFallo: "passwrod",
		},
		{
			nombre:        "tipo incorrecto",
			body:          `{"email":"a@b.com","password":"secreto123","age":"treinta"}`,
			status:        http.StatusUnprocessableEntity,
			campoConFallo: "age",
		},
		{
			nombre: "JSON mal formado",
			body:   `{"email":`,
			status: http.StatusBadRequest,
		},
		{
			nombre: "cuerpo vacío",
			body:   ``,
			status: http.StatusBadRequest,
		},
		{
			// Decode se para tras el primer objeto e ignoraría el segundo.
			nombre: "dos objetos JSON en el cuerpo",
			body:   `{"email":"a@b.com","password":"secreto123"}{"email":"c@d.com"}`,
			status: http.StatusBadRequest,
		},
	}

	for _, c := range casos {
		t.Run(c.nombre, func(t *testing.T) {
			_, err := httpx.Decode[createUser](postJSON(c.body))

			require.Error(t, err)
			e := errs.From(err)
			assert.Equal(t, c.status, e.Kind.Status())

			if c.campoConFallo != "" {
				require.NotEmpty(t, e.Fields, "el error debería señalar el campo culpable")
				assert.Equal(t, c.campoConFallo, e.Fields[0].Field)
				assert.NotEmpty(t, e.Fields[0].Message)
			}
		})
	}
}

// ─── Normalize ────────────────────────────────────────────────────────────

type registro struct {
	Email string `json:"email" validate:"required,email"`
	Name  string `json:"name"  validate:"required,min=2"`
}

func (r *registro) Normalize() {
	r.Email = strings.ToLower(strings.TrimSpace(r.Email))
	r.Name = strings.TrimSpace(r.Name)
}

func TestDecodeNormalizaAntesDeValidar(t *testing.T) {
	// Con los espacios, la regla `email` rechazaría este valor. Solo pasa si la
	// normalización se ejecuta primero.
	dto, err := httpx.Decode[registro](postJSON(`{"email":"  Ana@EJEMPLO.com  ","name":"  Ana  "}`))

	require.NoError(t, err, "un correo pegado con espacios debería aceptarse")
	assert.Equal(t, "ana@ejemplo.com", dto.Email)
	assert.Equal(t, "Ana", dto.Name)
}

// Normalizar no es lo mismo que dar por bueno: un valor que sigue siendo
// inválido después de limpiarlo se rechaza igual.
func TestDecodeValidaDespuesDeNormalizar(t *testing.T) {
	_, err := httpx.Decode[registro](postJSON(`{"email":"  no-es-correo  ","name":"Ana"}`))

	require.Error(t, err)
	assert.Equal(t, http.StatusUnprocessableEntity, errs.From(err).Kind.Status())
}

// Un nombre que solo tiene espacios queda vacío al recortarlo, y entonces
// incumple `required`. Sin normalizar, habría pasado la validación.
func TestDecodeDetectaValoresQueSoloTienenEspacios(t *testing.T) {
	_, err := httpx.Decode[registro](postJSON(`{"email":"a@b.com","name":"   "}`))

	require.Error(t, err)
	assert.Equal(t, http.StatusUnprocessableEntity, errs.From(err).Kind.Status())
}

// Los DTO sin Normalize siguen funcionando: el gancho es opcional.
func TestDecodeFuncionaSinNormalize(t *testing.T) {
	_, err := httpx.Decode[createUser](postJSON(`{"email":"a@b.com","password":"secreto123"}`))

	assert.NoError(t, err)
}

func TestDecodeRechazaContentTypeNoJSON(t *testing.T) {
	r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"email":"a@b.com"}`))
	r.Header.Set("Content-Type", "text/plain")

	_, err := httpx.Decode[createUser](r)

	require.Error(t, err)
	assert.Equal(t, http.StatusBadRequest, errs.From(err).Kind.Status())
}

func TestDecodeAceptaContentTypeConCharset(t *testing.T) {
	r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"email":"a@b.com","password":"secreto123"}`))
	r.Header.Set("Content-Type", "application/json; charset=utf-8")

	_, err := httpx.Decode[createUser](r)

	assert.NoError(t, err)
}

func TestDecodeRechazaCuerposEnormes(t *testing.T) {
	// Un JSON válido pero por encima del límite: lo que enviaría alguien
	// intentando agotar la memoria del proceso.
	enorme := `{"email":"` + strings.Repeat("a", int(httpx.MaxBodyBytes)+1) + `"}`

	_, err := httpx.Decode[createUser](postJSON(enorme))

	require.Error(t, err)
	assert.Equal(t, http.StatusRequestEntityTooLarge, errs.From(err).Kind.Status())
}

func TestParsePagination(t *testing.T) {
	casos := []struct {
		query         string
		page, perPage int
	}{
		{"", 1, 20},                    // valores por defecto
		{"?page=3&per_page=50", 3, 50}, // valores válidos
		{"?page=0", 1, 20},             // página cero -> primera
		{"?page=-5", 1, 20},            // página negativa -> primera
		{"?page=abc", 1, 20},           // basura -> se ignora, no falla
		{"?per_page=1000000", 1, 100},  // el tope protege a la base de datos
		{"?per_page=0", 1, 20},         // cero -> por defecto
	}

	for _, c := range casos {
		t.Run(c.query, func(t *testing.T) {
			p := httpx.ParsePagination(httptest.NewRequest(http.MethodGet, "/"+c.query, nil))

			assert.Equal(t, c.page, p.Page)
			assert.Equal(t, c.perPage, p.PerPage)
		})
	}
}

func TestPaginationOffset(t *testing.T) {
	// La primera página no salta nada; la tercera salta las dos anteriores.
	assert.Equal(t, 0, httpx.Pagination{Page: 1, PerPage: 20}.Offset())
	assert.Equal(t, 40, httpx.Pagination{Page: 3, PerPage: 20}.Offset())
}
