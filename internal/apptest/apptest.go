// Package apptest levanta la aplicación COMPLETA para pruebas de extremo a
// extremo.
//
// Es el nivel más alto de la pirámide de tests de este proyecto:
//
//	service_test.go     dobles en memoria      decisiones de negocio
//	repository_test.go  Postgres real          lo que solo Postgres sabe
//	handler_test.go     un módulo por HTTP     rutas, status, serialización
//	apptest             la aplicación entera   el cableado y lo transversal
//
// Cada nivel prueba algo que el de abajo no puede. Lo que solo se ve aquí: que
// el container conecte bien las piezas, que la cadena de middleware esté en el
// orden correcto, y que un usuario pueda recorrer un flujo completo pasando por
// varios módulos.
//
// Es también el más lento y el más frágil, así que aquí van pocos tests y
// gordos: recorridos completos, no casos límite. Los casos límite se prueban
// mejor abajo.
package apptest

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/SwodLore/web-base/core/database"
	"github.com/SwodLore/web-base/core/database/dbtest"
	"github.com/SwodLore/web-base/internal/config"
	"github.com/SwodLore/web-base/internal/container"
)

// App es la aplicación en marcha, lista para recibir peticiones.
type App struct {
	t   *testing.T
	DB  *database.DB
	Cfg *config.Config

	handler http.Handler
}

// New construye la aplicación completa contra la base de datos de pruebas.
//
// Usa el MISMO container.New que producción. Ese es el punto: si el cableado se
// rompe, estos tests se rompen. Un helper que montara los módulos a mano
// probaría un programa distinto del que se despliega.
func New(t *testing.T) *App {
	t.Helper()

	// dbtest abre la conexión y aplica las migraciones. El container volverá a
	// migrar y no encontrará nada pendiente; es idempotente.
	db := dbtest.New(t)
	Truncate(t, db)

	cfg := Config()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	c, err := container.New(ctx, cfg, silentLogger())
	if err != nil {
		dbtest.Skip(t, err)
	}
	t.Cleanup(func() { _ = c.Close() })

	return &App{t: t, DB: db, Cfg: cfg, handler: c.Handler}
}

// Config es la configuración de los tests de extremo a extremo.
func Config() *config.Config {
	return &config.Config{
		Env:      "test",
		LogLevel: "error",
		HTTP: config.HTTPConfig{
			Host:           "http://localhost",
			Port:           "8080",
			CORSOrigins:    []string{"*"},
			RequestTimeout: 10 * time.Second,
			MaxBodyBytes:   1 << 20,
		},
		DB: config.DBConfig{
			Host:     env("TEST_DB_HOST", "localhost"),
			Port:     env("TEST_DB_PORT", "5432"),
			User:     env("TEST_DB_USER", "webbase"),
			Password: env("TEST_DB_PASSWORD", "root1234"),

			// La MISMA base que abre dbtest.New, no la genérica. Si apuntaran a
			// bases distintas, Truncate vaciaría una tabla y la aplicación
			// leería otra.
			Name:         dbtest.Name(),
			SSLMode:      "disable",
			MaxOpenConns: 5,
			MaxIdleConns: 2,
			AutoMigrate:  true,
		},
		Security: config.SecurityConfig{
			// Coste 4, el mínimo de bcrypt. Con el coste real (10), cada alta
			// costaría ~60 ms y un recorrido completo se iría a segundos.
			BcryptCost:      4,
			JWTSecret:       strings.Repeat("clave-de-pruebas", 4),
			JWTIssuer:       "test",
			AccessTokenTTL:  time.Hour,
			RefreshTokenTTL: 24 * time.Hour,
		},
		RateLimit: config.RateLimitConfig{
			// Desactivado a propósito: un recorrido completo hace decenas de
			// peticiones seguidas desde la misma IP y el límite real las
			// cortaría. El limitador tiene sus propios tests en core/ratelimit
			// y core/middleware, que es donde toca probarlo.
			Enabled: false,
		},
	}
}

// Truncate vacía las tablas en el orden correcto.
//
// refresh_tokens antes que users porque apunta a ella por clave foránea. El
// CASCADE lo resolvería igualmente, pero decirlo explícitamente documenta la
// dependencia y falla de forma clara si algún día cambia.
func Truncate(t *testing.T, db *database.DB) {
	t.Helper()
	dbtest.Truncate(t, db, "refresh_tokens", "users")
}

// ─── Cliente ──────────────────────────────────────────────────────────────

// Response es una respuesta ya parseada.
type Response struct {
	Status int
	Body   map[string]any
	Raw    string
	Header http.Header
}

// ErrorCode devuelve el código de error, o "" si la respuesta no es un error.
func (r Response) ErrorCode() string {
	e, ok := r.Body["error"].(map[string]any)
	if !ok {
		return ""
	}
	code, _ := e["code"].(string)
	return code
}

// String devuelve el campo indicado como cadena. Falla el test si no está.
func (r Response) String(t *testing.T, key string) string {
	t.Helper()

	v, ok := r.Body[key].(string)
	if !ok {
		t.Fatalf("la respuesta no tiene el campo %q: %s", key, r.Raw)
	}
	return v
}

// Do ejecuta una petición contra la aplicación.
//
// Va por el http.Handler y no por un servidor de verdad: no hay puerto que
// reservar ni conexión TCP que abrir, así que es más rápido y no falla en CI
// por puertos ocupados. Todo lo que hay entre el router y la base de datos se
// ejecuta igual.
func (a *App) Do(method, path, body, token string) Response {
	a.t.Helper()

	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}

	req := httptest.NewRequest(method, path, r)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	w := httptest.NewRecorder()
	a.handler.ServeHTTP(w, req)

	resp := Response{Status: w.Code, Raw: w.Body.String(), Header: w.Header()}
	if w.Body.Len() > 0 {
		// Un cuerpo que no es JSON no rompe el test aquí: hay tests que
		// comprueban precisamente que una ruta responde algo que no lo es.
		_ = json.Unmarshal(w.Body.Bytes(), &resp.Body)
	}

	return resp
}

// ─── Sesiones ─────────────────────────────────────────────────────────────

// Session son las credenciales de un usuario que ha iniciado sesión.
type Session struct {
	app *App

	Access  string
	Refresh string
	UserID  string
	Email   string
}

// Get, Post, Patch y Delete ejecutan la petición con el token de la sesión.
func (s *Session) Get(path string) Response { return s.app.Do(http.MethodGet, path, "", s.Access) }

func (s *Session) Post(path, body string) Response {
	return s.app.Do(http.MethodPost, path, body, s.Access)
}

func (s *Session) Patch(path, body string) Response {
	return s.app.Do(http.MethodPatch, path, body, s.Access)
}

func (s *Session) Delete(path string) Response {
	return s.app.Do(http.MethodDelete, path, "", s.Access)
}

// Anon ejecuta una petición sin autenticar.
func (a *App) Anon(method, path, body string) Response {
	return a.Do(method, path, body, "")
}

const contraseñaDePrueba = "contraseña-larga"

// Register da de alta un usuario y devuelve su sesión.
func (a *App) Register(email string) *Session {
	a.t.Helper()

	resp := a.Anon(http.MethodPost, "/api/v1/auth/register",
		`{"email":"`+email+`","name":"Prueba","password":"`+contraseñaDePrueba+`"}`)

	if resp.Status != http.StatusCreated {
		a.t.Fatalf("el registro de %s falló con %d: %s", email, resp.Status, resp.Raw)
	}

	usuario, _ := resp.Body["user"].(map[string]any)
	id, _ := usuario["id"].(string)

	return &Session{
		app:     a,
		Access:  resp.String(a.t, "access_token"),
		Refresh: resp.String(a.t, "refresh_token"),
		UserID:  id,
		Email:   email,
	}
}

// Login abre sesión con un usuario existente.
func (a *App) Login(email string) *Session {
	a.t.Helper()

	resp := a.Anon(http.MethodPost, "/api/v1/auth/login",
		`{"email":"`+email+`","password":"`+contraseñaDePrueba+`"}`)

	if resp.Status != http.StatusOK {
		a.t.Fatalf("el login de %s falló con %d: %s", email, resp.Status, resp.Raw)
	}

	usuario, _ := resp.Body["user"].(map[string]any)
	id, _ := usuario["id"].(string)

	return &Session{
		app:     a,
		Access:  resp.String(a.t, "access_token"),
		Refresh: resp.String(a.t, "refresh_token"),
		UserID:  id,
		Email:   email,
	}
}

// RegisterAdmin crea un administrador.
//
// Registra por la API y luego asciende el rol ESCRIBIENDO EN LA BASE DE DATOS,
// porque por la API es imposible: el registro siempre da rol "user" y crear
// administradores exige ya ser uno. Es el huevo y la gallina, y no es un fallo
// del diseño sino su consecuencia deseada.
//
// En producción, ese primer administrador sale de una migración de datos o de
// un comando de CLI (fase 9). Que un test tenga que saltarse la API para
// conseguirlo es la señal de que la API está bien cerrada.
func (a *App) RegisterAdmin(email string) *Session {
	a.t.Helper()

	s := a.Register(email)

	err := a.DB.Session(context.Background()).
		Exec("UPDATE users SET role = 'admin' WHERE id = ?", s.UserID).Error
	if err != nil {
		a.t.Fatalf("ascendiendo a %s: %v", email, err)
	}

	// El rol viaja DENTRO del access token, así que el que tenemos sigue
	// diciendo "user". Hay que iniciar sesión otra vez para obtener uno que
	// diga "admin".
	//
	// No es un inconveniente del test: es exactamente lo que le pasa a un
	// usuario real al que ascienden, y la razón de que el access token dure
	// solo 15 minutos.
	return a.Login(email)
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// silentLogger descarta la salida: en un test lo que importa son las
// aserciones. Si necesitas ver los logs, cambia io.Discard por os.Stdout.
func silentLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}
