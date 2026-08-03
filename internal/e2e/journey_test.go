// Package e2e_test recorre la aplicación completa como lo haría un cliente.
//
// Aquí no se prueban casos límite —para eso están los tests de cada capa— sino
// RECORRIDOS: secuencias de peticiones que atraviesan varios módulos y en las
// que cada paso depende del anterior. Es lo único que detecta que el container
// conecte mal dos piezas que por separado funcionan.
package e2e_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SwodLore/web-base/internal/apptest"
)

// El recorrido de un usuario normal, de principio a fin.
func TestRecorridoDeUnUsuario(t *testing.T) {
	app := apptest.New(t)

	// 1. Se registra.
	ana := app.Register("ana@ejemplo.com")
	require.NotEmpty(t, ana.Access)
	require.NotEmpty(t, ana.Refresh)

	// 2. Consulta su perfil.
	perfil := ana.Get("/api/v1/auth/me")
	require.Equal(t, http.StatusOK, perfil.Status)
	assert.Equal(t, "ana@ejemplo.com", perfil.Body["email"])
	assert.Equal(t, "user", perfil.Body["role"])

	// 3. Cambia su nombre.
	editado := ana.Patch("/api/v1/users/"+ana.UserID, `{"name":"Ana María"}`)
	require.Equal(t, http.StatusOK, editado.Status)
	assert.Equal(t, "Ana María", editado.Body["name"])

	// 4. El cambio se ve en /me, sin renovar el token: el perfil se lee de la
	//    base de datos, no de las claims.
	assert.Equal(t, "Ana María", ana.Get("/api/v1/auth/me").Body["name"])

	// 5. Renueva la sesión y el token rota.
	renovado := app.Anon(http.MethodPost, "/api/v1/auth/refresh",
		`{"refresh_token":"`+ana.Refresh+`"}`)
	require.Equal(t, http.StatusOK, renovado.Status)
	nuevoRefresh := renovado.String(t, "refresh_token")
	assert.NotEqual(t, ana.Refresh, nuevoRefresh)

	// 6. El access token nuevo sirve.
	ana.Access = renovado.String(t, "access_token")
	assert.Equal(t, http.StatusOK, ana.Get("/api/v1/auth/me").Status)

	// 7. Cierra sesión.
	salida := app.Anon(http.MethodPost, "/api/v1/auth/logout",
		`{"refresh_token":"`+nuevoRefresh+`"}`)
	require.Equal(t, http.StatusNoContent, salida.Status)

	// 8. Y ya no puede renovar.
	tras := app.Anon(http.MethodPost, "/api/v1/auth/refresh",
		`{"refresh_token":"`+nuevoRefresh+`"}`)
	assert.Equal(t, http.StatusUnauthorized, tras.Status)
}

// El recorrido de un administrador gestionando usuarios.
func TestRecorridoDeUnAdministrador(t *testing.T) {
	app := apptest.New(t)

	jefa := app.RegisterAdmin("jefa@ejemplo.com")
	assert.Equal(t, "admin", jefa.Get("/api/v1/auth/me").Body["role"])

	// Crea una cuenta.
	creado := jefa.Post("/api/v1/users",
		`{"email":"nuevo@ejemplo.com","name":"Nuevo","password":"contraseña-larga"}`)
	require.Equal(t, http.StatusCreated, creado.Status)
	idNuevo := creado.String(t, "id")

	// La ve en el listado, junto a la suya.
	listado := jefa.Get("/api/v1/users?sort=email")
	require.Equal(t, http.StatusOK, listado.Status)
	assert.Len(t, listado.Body["data"], 2)
	assert.Equal(t, float64(2), listado.Body["meta"].(map[string]any)["total"])

	// La asciende.
	ascendido := jefa.Patch("/api/v1/users/"+idNuevo, `{"role":"admin"}`)
	require.Equal(t, http.StatusOK, ascendido.Status)
	assert.Equal(t, "admin", ascendido.Body["role"])

	// Y la borra.
	assert.Equal(t, http.StatusNoContent, jefa.Delete("/api/v1/users/"+idNuevo).Status)
	assert.Equal(t, http.StatusNotFound, jefa.Get("/api/v1/users/"+idNuevo).Status)
}

// El recorrido que NO debe funcionar. Un test de seguridad de extremo a extremo
// vale más que la suma de sus partes: comprueba que las defensas siguen puestas
// después de pasar por el container, el router y toda la cadena de middleware.
func TestUnUsuarioNormalNoPuedeEscalarPrivilegios(t *testing.T) {
	app := apptest.New(t)

	victima := app.Register("victima@ejemplo.com")
	atacante := app.Register("atacante@ejemplo.com")

	casos := []struct {
		nombre string
		hacer  func() apptest.Response
		status int
	}{
		{
			"registrarse pidiendo el rol admin",
			func() apptest.Response {
				return app.Anon(http.MethodPost, "/api/v1/auth/register",
					`{"email":"listo@ejemplo.com","name":"Listo","password":"contraseña-larga","role":"admin"}`)
			},
			http.StatusUnprocessableEntity,
		},
		{
			"ascenderse a sí mismo",
			func() apptest.Response {
				return atacante.Patch("/api/v1/users/"+atacante.UserID, `{"role":"admin"}`)
			},
			http.StatusForbidden,
		},
		{
			"leer el usuario de otro",
			func() apptest.Response { return atacante.Get("/api/v1/users/" + victima.UserID) },
			http.StatusForbidden,
		},
		{
			"editar el usuario de otro",
			func() apptest.Response {
				return atacante.Patch("/api/v1/users/"+victima.UserID, `{"name":"Pirateado"}`)
			},
			http.StatusForbidden,
		},
		{
			"borrar a otro",
			func() apptest.Response { return atacante.Delete("/api/v1/users/" + victima.UserID) },
			http.StatusForbidden,
		},
		{
			"listar todos los usuarios",
			func() apptest.Response { return atacante.Get("/api/v1/users") },
			http.StatusForbidden,
		},
		{
			"crear una cuenta",
			func() apptest.Response {
				return atacante.Post("/api/v1/users",
					`{"email":"suyo@ejemplo.com","name":"Suyo","password":"contraseña-larga"}`)
			},
			http.StatusForbidden,
		},
		{
			"entrar sin token",
			func() apptest.Response { return app.Anon(http.MethodGet, "/api/v1/users", "") },
			http.StatusUnauthorized,
		},
		{
			"entrar con un token inventado",
			func() apptest.Response { return app.Do(http.MethodGet, "/api/v1/users", "", "no.es.un.token") },
			http.StatusUnauthorized,
		},
	}

	for _, c := range casos {
		t.Run(c.nombre, func(t *testing.T) {
			assert.Equal(t, c.status, c.hacer().Status)
		})
	}

	// Y después de todos los intentos, la víctima sigue intacta.
	perfil := victima.Get("/api/v1/auth/me")
	assert.Equal(t, "user", perfil.Body["role"])
	assert.Equal(t, "Prueba", perfil.Body["name"])
}

// Comprueba que lo transversal de la fase 7 sigue en su sitio cuando la
// aplicación se monta de verdad. Ninguno de estos middlewares pertenece a un
// módulo, así que este es el único nivel donde se puede verificar que están.
func TestLoTransversalSeAplicaATodaLaAplicacion(t *testing.T) {
	app := apptest.New(t)

	t.Run("cabeceras de seguridad en todas las respuestas", func(t *testing.T) {
		// Incluida una que es un error: si las cabeceras dependieran del
		// handler, los errores saldrían sin ellas.
		for _, ruta := range []string{"/health", "/api/v1/users", "/no-existe"} {
			resp := app.Anon(http.MethodGet, ruta, "")

			assert.Equal(t, "nosniff", resp.Header.Get("X-Content-Type-Options"), ruta)
			assert.Equal(t, "DENY", resp.Header.Get("X-Frame-Options"), ruta)
			assert.Equal(t, "no-referrer", resp.Header.Get("Referrer-Policy"), ruta)
		}
	})

	t.Run("los errores salen siempre en JSON", func(t *testing.T) {
		resp := app.Anon(http.MethodGet, "/no-existe", "")

		assert.Equal(t, http.StatusNotFound, resp.Status)
		assert.Equal(t, "not_found", resp.ErrorCode())
		assert.NotEmpty(t, resp.Body["error"].(map[string]any)["request_id"],
			"el request_id permite encontrar la traza de este error concreto")
	})

	t.Run("un método no permitido devuelve 405 en JSON", func(t *testing.T) {
		resp := app.Anon(http.MethodDelete, "/health", "")

		assert.Equal(t, http.StatusMethodNotAllowed, resp.Status)
		assert.Equal(t, "method_not_allowed", resp.ErrorCode())
	})

	t.Run("health y ready responden a preguntas distintas", func(t *testing.T) {
		salud := app.Anon(http.MethodGet, "/health", "")
		assert.Equal(t, http.StatusOK, salud.Status)
		assert.NotContains(t, salud.Body, "checks", "/health no debe mirar componentes")

		listo := app.Anon(http.MethodGet, "/ready", "")
		assert.Equal(t, http.StatusOK, listo.Status)
		checks := listo.Body["checks"].(map[string]any)
		assert.Equal(t, "ok", checks["database"].(map[string]any)["status"])
	})
}

// La respuesta nunca debe contener nada de la contraseña, por ninguna ruta.
func TestNingunaRutaFiltraLaContraseña(t *testing.T) {
	app := apptest.New(t)

	jefa := app.RegisterAdmin("jefa@ejemplo.com")
	creado := jefa.Post("/api/v1/users",
		`{"email":"ana@ejemplo.com","name":"Ana","password":"muy-secreta-123"}`)
	require.Equal(t, http.StatusCreated, creado.Status)

	respuestas := []apptest.Response{
		creado,
		jefa.Get("/api/v1/users"),
		jefa.Get("/api/v1/users/" + creado.String(t, "id")),
		jefa.Get("/api/v1/auth/me"),
		app.Anon(http.MethodPost, "/api/v1/auth/login",
			`{"email":"ana@ejemplo.com","password":"muy-secreta-123"}`),
	}

	for i, r := range respuestas {
		assert.NotContains(t, r.Raw, "muy-secreta-123", "respuesta %d", i)
		assert.NotContains(t, r.Raw, "password_hash", "respuesta %d", i)
		assert.NotContains(t, r.Raw, "$2a$", "respuesta %d: ni el hash de bcrypt", i)
	}
}

// Dos sesiones del mismo usuario son independientes hasta que se detecta un
// robo. Recorre auth entero: login doble, rotación y cierre en cascada.
func TestSesionesIndependientesHastaQueSeDetectaUnRobo(t *testing.T) {
	app := apptest.New(t)

	app.Register("ana@ejemplo.com")

	movil := app.Login("ana@ejemplo.com")
	portatil := app.Login("ana@ejemplo.com")
	require.NotEqual(t, movil.Refresh, portatil.Refresh)

	// El móvil renueva; su token viejo queda gastado.
	renovado := app.Anon(http.MethodPost, "/api/v1/auth/refresh",
		`{"refresh_token":"`+movil.Refresh+`"}`)
	require.Equal(t, http.StatusOK, renovado.Status)

	// El portátil sigue funcionando: son sesiones distintas.
	assert.Equal(t, http.StatusOK, portatil.Get("/api/v1/auth/me").Status)

	// Alguien reutiliza el token gastado del móvil: es la señal de un robo.
	robo := app.Anon(http.MethodPost, "/api/v1/auth/refresh",
		`{"refresh_token":"`+movil.Refresh+`"}`)
	require.Equal(t, http.StatusUnauthorized, robo.Status)

	// Ahora sí caen TODAS las sesiones, también la del portátil.
	tras := app.Anon(http.MethodPost, "/api/v1/auth/refresh",
		`{"refresh_token":"`+portatil.Refresh+`"}`)
	assert.Equal(t, http.StatusUnauthorized, tras.Status,
		"al detectar el robo se cierra todo")
}
