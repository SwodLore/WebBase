package auth_test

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

	"github.com/SwodLore/web-base/core/database"
	"github.com/SwodLore/web-base/core/database/dbtest"
	"github.com/SwodLore/web-base/core/password"
	"github.com/SwodLore/web-base/core/token"
	"github.com/SwodLore/web-base/internal/modules/auth"
	"github.com/SwodLore/web-base/internal/modules/users"
)

const claveDePruebas = "una-clave-de-al-menos-32-caracteres!"

type entorno struct {
	router chi.Router
	db     *database.DB
	tokens *auth.Repository
	users  *users.Repository
}

func nuevoEntorno(t *testing.T) *entorno {
	t.Helper()

	db := dbtest.New(t)
	dbtest.Truncate(t, db, "refresh_tokens", "users")

	userRepo := users.NewRepository(db)
	tokenRepo := auth.NewRepository(db)

	// Coste 4: aquí se prueba el flujo, no la resistencia de bcrypt.
	hasher := password.Bcrypt{Cost: 4}
	userSvc := users.NewService(userRepo, hasher)

	jwt, err := token.NewJWT(claveDePruebas, "test", time.Hour)
	require.NoError(t, err)

	svc := auth.NewService(userSvc, tokenRepo, hasher, jwt, db, 7*24*time.Hour)

	r := chi.NewRouter()
	// Sin limitador: estos tests hacen muchas peticiones seguidas a /login y
	// /refresh a propósito, y el límite real las cortaría. El limitador tiene
	// sus propios tests en core/ratelimit y core/middleware.
	auth.NewModule(auth.NewHandler(svc), jwt, nil).Mount(r)

	return &entorno{router: r, db: db, tokens: tokenRepo, users: userRepo}
}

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

// registrar da de alta un usuario y devuelve sus dos tokens.
func (e *entorno) registrar(t *testing.T, email string) (acceso, refresco string) {
	t.Helper()

	w, body := e.pedir(t, http.MethodPost, "/api/v1/auth/register",
		`{"email":"`+email+`","name":"Prueba","password":"contraseña-larga"}`, "")
	require.Equal(t, http.StatusCreated, w.Code, "cuerpo: %v", body)

	return body["access_token"].(string), body["refresh_token"].(string)
}

// ─── Registro ─────────────────────────────────────────────────────────────

func TestRegistroDevuelveTokensYUsuario(t *testing.T) {
	e := nuevoEntorno(t)

	w, body := e.pedir(t, http.MethodPost, "/api/v1/auth/register",
		`{"email":"ana@ejemplo.com","name":"Ana","password":"contraseña-larga"}`, "")

	require.Equal(t, http.StatusCreated, w.Code)
	assert.NotEmpty(t, body["access_token"])
	assert.NotEmpty(t, body["refresh_token"])
	assert.Equal(t, "Bearer", body["token_type"])
	assert.Positive(t, body["expires_in"])

	usuario := body["user"].(map[string]any)
	assert.Equal(t, "ana@ejemplo.com", usuario["email"])
	assert.Equal(t, "user", usuario["role"])
}

// La decisión de seguridad más importante del módulo: nadie se registra como
// administrador. El campo no existe en el DTO, así que DisallowUnknownFields
// lo rechaza y queda constancia del intento.
func TestElRegistroNoAceptaElCampoRol(t *testing.T) {
	e := nuevoEntorno(t)

	w, body := e.pedir(t, http.MethodPost, "/api/v1/auth/register",
		`{"email":"listo@ejemplo.com","name":"Listo","password":"contraseña-larga","role":"admin"}`, "")

	require.Equal(t, http.StatusUnprocessableEntity, w.Code)
	campos := body["error"].(map[string]any)["fields"].([]any)
	assert.Equal(t, "role", campos[0].(map[string]any)["field"])
}

func TestElRegistroNoFiltraLaContraseña(t *testing.T) {
	e := nuevoEntorno(t)

	w, _ := e.pedir(t, http.MethodPost, "/api/v1/auth/register",
		`{"email":"ana@ejemplo.com","name":"Ana","password":"contraseña-secreta"}`, "")

	assert.NotContains(t, w.Body.String(), "contraseña-secreta")
	assert.NotContains(t, w.Body.String(), "$2a$")
}

func TestRegistroConCorreoRepetido(t *testing.T) {
	e := nuevoEntorno(t)
	e.registrar(t, "repe@ejemplo.com")

	w, body := e.pedir(t, http.MethodPost, "/api/v1/auth/register",
		`{"email":"repe@ejemplo.com","name":"Otro","password":"contraseña-larga"}`, "")

	assert.Equal(t, http.StatusConflict, w.Code)
	assert.Equal(t, "email_taken", body["error"].(map[string]any)["code"])
}

// ─── Login ────────────────────────────────────────────────────────────────

func TestLoginCorrecto(t *testing.T) {
	e := nuevoEntorno(t)
	e.registrar(t, "ana@ejemplo.com")

	w, body := e.pedir(t, http.MethodPost, "/api/v1/auth/login",
		`{"email":"ana@ejemplo.com","password":"contraseña-larga"}`, "")

	require.Equal(t, http.StatusOK, w.Code)
	assert.NotEmpty(t, body["access_token"])
}

func TestLoginIgnoraMayusculasEnElCorreo(t *testing.T) {
	e := nuevoEntorno(t)
	e.registrar(t, "ana@ejemplo.com")

	w, _ := e.pedir(t, http.MethodPost, "/api/v1/auth/login",
		`{"email":"  ANA@Ejemplo.COM  ","password":"contraseña-larga"}`, "")

	assert.Equal(t, http.StatusOK, w.Code)
}

// El test que impide convertir el login en un detector de cuentas: un correo
// inexistente y una contraseña incorrecta deben ser indistinguibles.
func TestLoginNoRevelaSiLaCuentaExiste(t *testing.T) {
	e := nuevoEntorno(t)
	e.registrar(t, "existe@ejemplo.com")

	wNoExiste, bodyNoExiste := e.pedir(t, http.MethodPost, "/api/v1/auth/login",
		`{"email":"no-existe@ejemplo.com","password":"contraseña-larga"}`, "")

	wMalPass, bodyMalPass := e.pedir(t, http.MethodPost, "/api/v1/auth/login",
		`{"email":"existe@ejemplo.com","password":"contraseña-equivocada"}`, "")

	assert.Equal(t, http.StatusUnauthorized, wNoExiste.Code)
	assert.Equal(t, http.StatusUnauthorized, wMalPass.Code)

	// Mismo status, mismo código y mismo mensaje: la respuesta no distingue
	// los dos casos.
	assert.Equal(t, bodyNoExiste["error"], bodyMalPass["error"])
}

// ─── Sesión: /me ──────────────────────────────────────────────────────────

func TestMeRequiereSesion(t *testing.T) {
	e := nuevoEntorno(t)

	w, _ := e.pedir(t, http.MethodGet, "/api/v1/auth/me", "", "")

	assert.Equal(t, http.StatusUnauthorized, w.Code)
}

func TestMeDevuelveElUsuarioDeLaSesion(t *testing.T) {
	e := nuevoEntorno(t)
	acceso, _ := e.registrar(t, "ana@ejemplo.com")

	w, body := e.pedir(t, http.MethodGet, "/api/v1/auth/me", "", acceso)

	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "ana@ejemplo.com", body["email"])
}

// /me lee de la base de datos y no de las claims: un cambio de nombre debe
// verse sin esperar a que caduque el token.
func TestMeReflejaLosCambiosSinRenovarElToken(t *testing.T) {
	e := nuevoEntorno(t)
	acceso, _ := e.registrar(t, "ana@ejemplo.com")

	u, err := e.users.ByEmail(context.Background(), "ana@ejemplo.com")
	require.NoError(t, err)
	u.Name = "Nombre Cambiado"
	require.NoError(t, e.users.Update(context.Background(), u))

	_, body := e.pedir(t, http.MethodGet, "/api/v1/auth/me", "", acceso)

	assert.Equal(t, "Nombre Cambiado", body["name"])
}

// ─── Refresco y rotación ──────────────────────────────────────────────────

func TestRefrescoDevuelveTokensNuevos(t *testing.T) {
	e := nuevoEntorno(t)
	accesoViejo, refrescoViejo := e.registrar(t, "ana@ejemplo.com")

	w, body := e.pedir(t, http.MethodPost, "/api/v1/auth/refresh",
		`{"refresh_token":"`+refrescoViejo+`"}`, "")

	require.Equal(t, http.StatusOK, w.Code)
	assert.NotEmpty(t, body["access_token"])
	assert.NotEqual(t, refrescoViejo, body["refresh_token"], "el refresh token debe rotar")
	_ = accesoViejo
}

// La rotación en acción: el token usado deja de servir inmediatamente.
func TestElRefreshTokenSoloSirveUnaVez(t *testing.T) {
	e := nuevoEntorno(t)
	_, refresco := e.registrar(t, "ana@ejemplo.com")

	w, _ := e.pedir(t, http.MethodPost, "/api/v1/auth/refresh",
		`{"refresh_token":"`+refresco+`"}`, "")
	require.Equal(t, http.StatusOK, w.Code)

	w, body := e.pedir(t, http.MethodPost, "/api/v1/auth/refresh",
		`{"refresh_token":"`+refresco+`"}`, "")

	assert.Equal(t, http.StatusUnauthorized, w.Code)
	assert.Equal(t, "invalid_session", body["error"].(map[string]any)["code"])
}

// La detección de robo: reutilizar un token ya gastado cierra TODAS las
// sesiones del usuario, porque no hay forma de saber quién es el legítimo.
func TestReutilizarUnTokenCierraTodasLasSesiones(t *testing.T) {
	e := nuevoEntorno(t)
	_, refrescoRobado := e.registrar(t, "ana@ejemplo.com")

	// El usuario legítimo refresca: obtiene un par nuevo y el viejo queda
	// revocado.
	_, body := e.pedir(t, http.MethodPost, "/api/v1/auth/refresh",
		`{"refresh_token":"`+refrescoRobado+`"}`, "")
	refrescoLegitimo := body["refresh_token"].(string)

	// El ladrón usa la copia que se llevó.
	w, _ := e.pedir(t, http.MethodPost, "/api/v1/auth/refresh",
		`{"refresh_token":"`+refrescoRobado+`"}`, "")
	require.Equal(t, http.StatusUnauthorized, w.Code)

	// Y como consecuencia, el token del usuario legítimo TAMBIÉN deja de
	// funcionar: se cierra todo y hay que volver a entrar con la contraseña,
	// que el ladrón no tiene.
	w, _ = e.pedir(t, http.MethodPost, "/api/v1/auth/refresh",
		`{"refresh_token":"`+refrescoLegitimo+`"}`, "")
	assert.Equal(t, http.StatusUnauthorized, w.Code,
		"al detectar el robo se cierran todas las sesiones")
}

func TestRefrescoRechazaUnTokenInventado(t *testing.T) {
	e := nuevoEntorno(t)

	w, body := e.pedir(t, http.MethodPost, "/api/v1/auth/refresh",
		`{"refresh_token":"esto-me-lo-acabo-de-inventar"}`, "")

	assert.Equal(t, http.StatusUnauthorized, w.Code)
	assert.Equal(t, "invalid_session", body["error"].(map[string]any)["code"])
}

// En la base de datos solo debe existir el hash, nunca el token.
func TestElRefreshTokenSeGuardaHasheado(t *testing.T) {
	e := nuevoEntorno(t)
	_, refresco := e.registrar(t, "ana@ejemplo.com")

	// Buscar por el token en claro no encuentra nada...
	_, err := e.tokens.ByHash(context.Background(), refresco)
	assert.Error(t, err)

	// ...pero por su hash, sí.
	guardado, err := e.tokens.ByHash(context.Background(), token.HashOpaque(refresco))
	require.NoError(t, err)
	assert.NotEqual(t, refresco, guardado.TokenHash)
}

// ─── Cierre de sesión ─────────────────────────────────────────────────────

func TestLogoutInvalidaElRefreshToken(t *testing.T) {
	e := nuevoEntorno(t)
	_, refresco := e.registrar(t, "ana@ejemplo.com")

	w, _ := e.pedir(t, http.MethodPost, "/api/v1/auth/logout",
		`{"refresh_token":"`+refresco+`"}`, "")
	require.Equal(t, http.StatusNoContent, w.Code)

	w, _ = e.pedir(t, http.MethodPost, "/api/v1/auth/refresh",
		`{"refresh_token":"`+refresco+`"}`, "")
	assert.Equal(t, http.StatusUnauthorized, w.Code)
}

// Cerrar sesión debe funcionar siempre: si fallara con un token desconocido,
// sería otra forma de averiguar si un token es válido.
func TestLogoutConUnTokenDesconocidoNoFalla(t *testing.T) {
	e := nuevoEntorno(t)

	w, _ := e.pedir(t, http.MethodPost, "/api/v1/auth/logout",
		`{"refresh_token":"nunca-existio"}`, "")

	assert.Equal(t, http.StatusNoContent, w.Code)
}

func TestLogoutAllCierraTodasLasSesiones(t *testing.T) {
	e := nuevoEntorno(t)
	acceso, refrescoUno := e.registrar(t, "ana@ejemplo.com")

	// Una segunda sesión, como si entrara desde otro dispositivo.
	_, body := e.pedir(t, http.MethodPost, "/api/v1/auth/login",
		`{"email":"ana@ejemplo.com","password":"contraseña-larga"}`, "")
	refrescoDos := body["refresh_token"].(string)

	w, _ := e.pedir(t, http.MethodPost, "/api/v1/auth/logout-all", "", acceso)
	require.Equal(t, http.StatusNoContent, w.Code)

	for i, refresco := range []string{refrescoUno, refrescoDos} {
		w, _ := e.pedir(t, http.MethodPost, "/api/v1/auth/refresh",
			`{"refresh_token":"`+refresco+`"}`, "")
		assert.Equal(t, http.StatusUnauthorized, w.Code, "sesión %d", i+1)
	}
}

func TestLogoutAllRequiereSesion(t *testing.T) {
	e := nuevoEntorno(t)

	w, _ := e.pedir(t, http.MethodPost, "/api/v1/auth/logout-all", "", "")

	assert.Equal(t, http.StatusUnauthorized, w.Code)
}

// ─── Transaccionalidad ────────────────────────────────────────────────────

// Refresh corre dentro de una transacción: revocar el viejo y crear el nuevo
// son una sola operación. Tras un refresco correcto debe haber exactamente un
// token vivo, ni cero (se perdió la sesión) ni dos (el viejo sigue sirviendo).
func TestElRefrescoDejaExactamenteUnaSesionViva(t *testing.T) {
	e := nuevoEntorno(t)
	_, refresco := e.registrar(t, "ana@ejemplo.com")

	w, _ := e.pedir(t, http.MethodPost, "/api/v1/auth/refresh",
		`{"refresh_token":"`+refresco+`"}`, "")
	require.Equal(t, http.StatusOK, w.Code)

	var vivos int64
	require.NoError(t, e.db.Session(context.Background()).
		Model(&auth.RefreshToken{}).
		Where("revoked_at IS NULL").
		Count(&vivos).Error)

	assert.Equal(t, int64(1), vivos)
}
