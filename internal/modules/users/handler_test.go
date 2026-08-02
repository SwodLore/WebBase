package users_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SwodLore/web-base/core/database/dbtest"
	"github.com/SwodLore/web-base/core/password"
	"github.com/SwodLore/web-base/core/token"
	"github.com/SwodLore/web-base/internal/modules/users"
)

// Tests de la pila completa: router → middleware de autenticación → handler →
// service → repository → Postgres. Es el nivel que detecta lo que ninguna capa
// por separado ve: una ruta sin proteger, un status equivocado, un campo que se
// filtra al JSON.

// entorno reúne el router y lo necesario para autenticarse contra él.
type entorno struct {
	router chi.Router
	jwt    *token.JWT
	repo   *users.Repository
}

func nuevoEntorno(t *testing.T) *entorno {
	t.Helper()

	db := dbtest.New(t)
	dbtest.Truncate(t, db, "refresh_tokens", "users")

	repo := users.NewRepository(db)
	// Coste 4, el mínimo de bcrypt: aquí se prueba el flujo HTTP, no la
	// resistencia del hash. Con el coste por defecto cada alta costaría ~60 ms.
	svc := users.NewService(repo, password.Bcrypt{Cost: 4})

	jwt, err := token.NewJWT(strings.Repeat("clave-de-pruebas", 4), "test", time.Hour)
	require.NoError(t, err)

	r := chi.NewRouter()
	users.NewModule(users.NewHandler(svc), jwt).Mount(r)

	return &entorno{router: r, jwt: jwt, repo: repo}
}

// usuario inserta un usuario con el rol indicado y devuelve su token de acceso.
//
// Se inserta por el repositorio y no por la API porque crear usuarios ya exige
// ser administrador: sin esto no habría forma de conseguir el primero. Es el
// mismo problema del huevo y la gallina que en producción resuelve una
// migración de datos o un comando de CLI.
func (e *entorno) usuario(t *testing.T, email string, rol users.Role) (*users.User, string) {
	t.Helper()

	u := &users.User{
		Email:        email,
		Name:         "Prueba " + email,
		PasswordHash: "hash-de-prueba",
		Role:         rol,
	}
	require.NoError(t, e.repo.Create(context.Background(), u))

	acceso, _, err := e.jwt.Issue(u.ID, u.Role.String())
	require.NoError(t, err)

	return u, acceso
}

// pedir ejecuta una petición con el token indicado ("" para no autenticarse).
func (e *entorno) pedir(t *testing.T, metodo, ruta, cuerpo, acceso string) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()

	req := httptest.NewRequest(metodo, ruta, strings.NewReader(cuerpo))
	if cuerpo != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if acceso != "" {
		req.Header.Set("Authorization", "Bearer "+acceso)
	}

	w := httptest.NewRecorder()
	e.router.ServeHTTP(w, req)

	var body map[string]any
	if w.Body.Len() > 0 {
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body), "cuerpo: %s", w.Body.String())
	}

	return w, body
}

const rutaBase = "/api/v1/users"

// ─── Protección de las rutas ──────────────────────────────────────────────
//
// Este bloque es el más importante del archivo: comprueba que NINGUNA ruta de
// usuarios queda abierta. Un test así es lo que convierte "creo que lo protegí"
// en "está protegido".

func TestHTTPTodasLasRutasExigenSesion(t *testing.T) {
	e := nuevoEntorno(t)
	_, _ = e.usuario(t, "existe@ejemplo.com", users.RoleUser)

	rutas := []struct{ metodo, ruta string }{
		{http.MethodPost, rutaBase},
		{http.MethodGet, rutaBase},
		{http.MethodGet, rutaBase + "/0199aaaa-bbbb-7ccc-8ddd-eeeeffff0000"},
		{http.MethodPatch, rutaBase + "/0199aaaa-bbbb-7ccc-8ddd-eeeeffff0000"},
		{http.MethodDelete, rutaBase + "/0199aaaa-bbbb-7ccc-8ddd-eeeeffff0000"},
	}

	for _, r := range rutas {
		t.Run(r.metodo+" "+r.ruta, func(t *testing.T) {
			w, _ := e.pedir(t, r.metodo, r.ruta, `{}`, "")
			assert.Equal(t, http.StatusUnauthorized, w.Code)
		})
	}
}

func TestHTTPRechazaUnTokenFalsificado(t *testing.T) {
	e := nuevoEntorno(t)

	// Un JWT firmado con otra clave.
	otro, err := token.NewJWT(strings.Repeat("clave-del-atacante", 4), "test", time.Hour)
	require.NoError(t, err)
	u, _ := e.usuario(t, "victima@ejemplo.com", users.RoleUser)
	falso, _, err := otro.Issue(u.ID, "admin")
	require.NoError(t, err)

	w, _ := e.pedir(t, http.MethodGet, rutaBase, "", falso)

	assert.Equal(t, http.StatusUnauthorized, w.Code)
}

func TestHTTPRechazaUnTokenCaducado(t *testing.T) {
	e := nuevoEntorno(t)
	u, _ := e.usuario(t, "ana@ejemplo.com", users.RoleAdmin)

	caducado, err := token.NewJWT(strings.Repeat("clave-de-pruebas", 4), "test", time.Nanosecond)
	require.NoError(t, err)
	acceso, _, err := caducado.Issue(u.ID, u.Role.String())
	require.NoError(t, err)

	time.Sleep(2 * time.Millisecond)
	w, body := e.pedir(t, http.MethodGet, rutaBase, "", acceso)

	assert.Equal(t, http.StatusUnauthorized, w.Code)
	// El código distingue "caducado" de "inválido" para que el cliente sepa que
	// debe refrescar en vez de mandar al usuario al login.
	assert.Equal(t, "token_expired", body["error"].(map[string]any)["code"])
}

func TestHTTPRechazaCabecerasMalFormadas(t *testing.T) {
	e := nuevoEntorno(t)
	_, acceso := e.usuario(t, "ana@ejemplo.com", users.RoleAdmin)

	casos := []struct{ nombre, cabecera string }{
		{"sin esquema", acceso},
		{"esquema equivocado", "Basic " + acceso},
		{"token vacío", "Bearer "},
	}

	for _, c := range casos {
		t.Run(c.nombre, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, rutaBase, nil)
			req.Header.Set("Authorization", c.cabecera)

			w := httptest.NewRecorder()
			e.router.ServeHTTP(w, req)

			assert.Equal(t, http.StatusUnauthorized, w.Code)
		})
	}
}

// El esquema es insensible a mayúsculas según el RFC 7235.
func TestHTTPAceptaBearerEnMinusculas(t *testing.T) {
	e := nuevoEntorno(t)
	_, acceso := e.usuario(t, "ana@ejemplo.com", users.RoleAdmin)

	req := httptest.NewRequest(http.MethodGet, rutaBase, nil)
	req.Header.Set("Authorization", "bearer "+acceso)

	w := httptest.NewRecorder()
	e.router.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
}

// ─── Autorización por rol ─────────────────────────────────────────────────

func TestHTTPSoloAdminListaYCrea(t *testing.T) {
	e := nuevoEntorno(t)
	_, deUsuario := e.usuario(t, "normal@ejemplo.com", users.RoleUser)

	w, _ := e.pedir(t, http.MethodGet, rutaBase, "", deUsuario)
	assert.Equal(t, http.StatusForbidden, w.Code, "listar es cosa de administradores")

	w, _ = e.pedir(t, http.MethodPost, rutaBase,
		`{"email":"nuevo@ejemplo.com","name":"Nuevo","password":"contraseña-larga"}`, deUsuario)
	assert.Equal(t, http.StatusForbidden, w.Code)
}

func TestHTTPElAdminPuedeCrearYListar(t *testing.T) {
	e := nuevoEntorno(t)
	_, deAdmin := e.usuario(t, "jefa@ejemplo.com", users.RoleAdmin)

	w, body := e.pedir(t, http.MethodPost, rutaBase,
		`{"email":"nuevo@ejemplo.com","name":"Nuevo","password":"contraseña-larga"}`, deAdmin)
	require.Equal(t, http.StatusCreated, w.Code, "cuerpo: %v", body)

	w, body = e.pedir(t, http.MethodGet, rutaBase, "", deAdmin)
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Len(t, body["data"], 2)
}

func TestHTTPSoloAdminBorra(t *testing.T) {
	e := nuevoEntorno(t)
	victima, _ := e.usuario(t, "victima@ejemplo.com", users.RoleUser)
	_, deUsuario := e.usuario(t, "normal@ejemplo.com", users.RoleUser)
	_, deAdmin := e.usuario(t, "jefa@ejemplo.com", users.RoleAdmin)

	ruta := rutaBase + "/" + victima.ID.String()

	w, _ := e.pedir(t, http.MethodDelete, ruta, "", deUsuario)
	assert.Equal(t, http.StatusForbidden, w.Code)

	w, _ = e.pedir(t, http.MethodDelete, ruta, "", deAdmin)
	assert.Equal(t, http.StatusNoContent, w.Code)
}

// ─── Autorización por propiedad ───────────────────────────────────────────

func TestHTTPCadaUnoVeSuUsuario(t *testing.T) {
	e := nuevoEntorno(t)
	u, acceso := e.usuario(t, "ana@ejemplo.com", users.RoleUser)

	w, body := e.pedir(t, http.MethodGet, rutaBase+"/"+u.ID.String(), "", acceso)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "ana@ejemplo.com", body["email"])
}

func TestHTTPNadieVeElUsuarioDeOtro(t *testing.T) {
	e := nuevoEntorno(t)
	otra, _ := e.usuario(t, "otra@ejemplo.com", users.RoleUser)
	_, acceso := e.usuario(t, "ana@ejemplo.com", users.RoleUser)

	w, _ := e.pedir(t, http.MethodGet, rutaBase+"/"+otra.ID.String(), "", acceso)

	assert.Equal(t, http.StatusForbidden, w.Code)
}

func TestHTTPElAdminVeACualquiera(t *testing.T) {
	e := nuevoEntorno(t)
	otra, _ := e.usuario(t, "otra@ejemplo.com", users.RoleUser)
	_, deAdmin := e.usuario(t, "jefa@ejemplo.com", users.RoleAdmin)

	w, _ := e.pedir(t, http.MethodGet, rutaBase+"/"+otra.ID.String(), "", deAdmin)

	assert.Equal(t, http.StatusOK, w.Code)
}

func TestHTTPCadaUnoEditaSuNombre(t *testing.T) {
	e := nuevoEntorno(t)
	u, acceso := e.usuario(t, "ana@ejemplo.com", users.RoleUser)

	w, body := e.pedir(t, http.MethodPatch, rutaBase+"/"+u.ID.String(), `{"name":"Ana María"}`, acceso)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "Ana María", body["name"])
}

// El agujero clásico de una autorización que se queda en "¿es el dueño?" sin
// mirar QUÉ se está cambiando.
func TestHTTPNadieSeAsciendeASiMismo(t *testing.T) {
	e := nuevoEntorno(t)
	u, acceso := e.usuario(t, "ana@ejemplo.com", users.RoleUser)

	w, _ := e.pedir(t, http.MethodPatch, rutaBase+"/"+u.ID.String(), `{"role":"admin"}`, acceso)

	assert.Equal(t, http.StatusForbidden, w.Code)

	// Y sigue siendo un usuario normal.
	recargado, err := e.repo.ByID(context.Background(), u.ID)
	require.NoError(t, err)
	assert.Equal(t, users.RoleUser, recargado.Role)
}

func TestHTTPElAdminSiPuedeCambiarRoles(t *testing.T) {
	e := nuevoEntorno(t)
	u, _ := e.usuario(t, "ana@ejemplo.com", users.RoleUser)
	_, deAdmin := e.usuario(t, "jefa@ejemplo.com", users.RoleAdmin)

	w, body := e.pedir(t, http.MethodPatch, rutaBase+"/"+u.ID.String(), `{"role":"admin"}`, deAdmin)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "admin", body["role"])
}

// ─── Comportamiento del CRUD ──────────────────────────────────────────────

func TestHTTPLaRespuestaNoFiltraLaContraseña(t *testing.T) {
	e := nuevoEntorno(t)
	_, deAdmin := e.usuario(t, "jefa@ejemplo.com", users.RoleAdmin)

	w, body := e.pedir(t, http.MethodPost, rutaBase,
		`{"email":"ana@ejemplo.com","name":"Ana","password":"contraseña-secreta"}`, deAdmin)

	require.Equal(t, http.StatusCreated, w.Code)

	cuerpo := w.Body.String()
	assert.NotContains(t, cuerpo, "contraseña-secreta")
	assert.NotContains(t, cuerpo, "password")
	assert.NotContains(t, cuerpo, "$2a$", "ni siquiera el hash de bcrypt")

	_, tienePassword := body["password_hash"]
	assert.False(t, tienePassword)
}

func TestHTTPCrearRechazaDatosInvalidos(t *testing.T) {
	e := nuevoEntorno(t)
	_, deAdmin := e.usuario(t, "jefa@ejemplo.com", users.RoleAdmin)

	casos := []struct {
		nombre string
		cuerpo string
		status int
	}{
		{"correo inválido", `{"email":"no-es-correo","name":"Ana","password":"contraseña-larga"}`, 422},
		{"falta el nombre", `{"email":"a@b.com","password":"contraseña-larga"}`, 422},
		{"contraseña corta", `{"email":"a@b.com","name":"Ana","password":"corta"}`, 422},
		{"rol inexistente", `{"email":"a@b.com","name":"Ana","password":"contraseña-larga","role":"jefe"}`, 422},
		{"JSON roto", `{"email":`, 400},
	}

	for _, c := range casos {
		t.Run(c.nombre, func(t *testing.T) {
			w, body := e.pedir(t, http.MethodPost, rutaBase, c.cuerpo, deAdmin)

			assert.Equal(t, c.status, w.Code)
			assert.NotEmpty(t, body["error"])
		})
	}
}

func TestHTTPCorreoDuplicadoDevuelve409(t *testing.T) {
	e := nuevoEntorno(t)
	_, deAdmin := e.usuario(t, "jefa@ejemplo.com", users.RoleAdmin)

	cuerpo := `{"email":"repe@ejemplo.com","name":"Uno","password":"contraseña-larga"}`
	w, _ := e.pedir(t, http.MethodPost, rutaBase, cuerpo, deAdmin)
	require.Equal(t, http.StatusCreated, w.Code)

	w, body := e.pedir(t, http.MethodPost, rutaBase, cuerpo, deAdmin)

	assert.Equal(t, http.StatusConflict, w.Code)
	assert.Equal(t, "email_taken", body["error"].(map[string]any)["code"])
}

func TestHTTPNormalizaAlCrear(t *testing.T) {
	e := nuevoEntorno(t)
	_, deAdmin := e.usuario(t, "jefa@ejemplo.com", users.RoleAdmin)

	w, body := e.pedir(t, http.MethodPost, rutaBase,
		`{"email":"  Ana@EJEMPLO.com  ","name":"  Ana  ","password":"contraseña-larga"}`, deAdmin)

	require.Equal(t, http.StatusCreated, w.Code)
	assert.Equal(t, "ana@ejemplo.com", body["email"])
	assert.Equal(t, "Ana", body["name"])
}

func TestHTTPIdentificadorMalFormadoDevuelve400(t *testing.T) {
	e := nuevoEntorno(t)
	_, deAdmin := e.usuario(t, "jefa@ejemplo.com", users.RoleAdmin)

	w, _ := e.pedir(t, http.MethodGet, rutaBase+"/no-es-un-uuid", "", deAdmin)

	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestHTTPListarConMetadatos(t *testing.T) {
	e := nuevoEntorno(t)
	_, deAdmin := e.usuario(t, "aaa@ejemplo.com", users.RoleAdmin)
	_, _ = e.usuario(t, "bbb@ejemplo.com", users.RoleUser)

	w, body := e.pedir(t, http.MethodGet, rutaBase+"?per_page=1&sort=email", "", deAdmin)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Len(t, body["data"], 1)

	meta := body["meta"].(map[string]any)
	assert.Equal(t, float64(2), meta["total"])
	assert.Equal(t, float64(2), meta["total_pages"])
}

func TestHTTPElCorreoNoSePuedeCambiar(t *testing.T) {
	e := nuevoEntorno(t)
	u, acceso := e.usuario(t, "ana@ejemplo.com", users.RoleUser)

	w, _ := e.pedir(t, http.MethodPatch, rutaBase+"/"+u.ID.String(),
		`{"email":"otra@ejemplo.com"}`, acceso)

	// DisallowUnknownFields lo rechaza: el campo no existe en UpdateRequest.
	assert.Equal(t, http.StatusUnprocessableEntity, w.Code)
}

func TestHTTPBorrarDosVecesDevuelve404(t *testing.T) {
	e := nuevoEntorno(t)
	victima, _ := e.usuario(t, "victima@ejemplo.com", users.RoleUser)
	_, deAdmin := e.usuario(t, "jefa@ejemplo.com", users.RoleAdmin)

	ruta := rutaBase + "/" + victima.ID.String()

	w, _ := e.pedir(t, http.MethodDelete, ruta, "", deAdmin)
	require.Equal(t, http.StatusNoContent, w.Code)

	w, _ = e.pedir(t, http.MethodDelete, ruta, "", deAdmin)
	assert.Equal(t, http.StatusNotFound, w.Code)
}
