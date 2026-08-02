package users_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SwodLore/web-base/core/database"
	"github.com/SwodLore/web-base/core/database/dbtest"
	"github.com/SwodLore/web-base/core/errs"
	"github.com/SwodLore/web-base/core/httpx"
	"github.com/SwodLore/web-base/internal/modules/users"
)

// Estos tests sí usan Postgres, porque comprueban justo lo que solo Postgres
// sabe: que el índice único es insensible a mayúsculas, que el orden es el
// pedido, que el total de un listado paginado cuadra con el filtro.

func repositorio(t *testing.T) *users.Repository {
	t.Helper()
	db := dbtest.New(t)
	dbtest.Truncate(t, db, "users")
	return users.NewRepository(db)
}

func insertar(t *testing.T, r *users.Repository, email, nombre string, rol users.Role) *users.User {
	t.Helper()
	u := &users.User{
		Email:        email,
		Name:         nombre,
		PasswordHash: "hash-de-prueba",
		Role:         rol,
	}
	require.NoError(t, r.Create(context.Background(), u))
	return u
}

// ─── Create y unicidad ────────────────────────────────────────────────────

func TestRepoCreateAsignaID(t *testing.T) {
	r := repositorio(t)

	u := insertar(t, r, "ana@ejemplo.com", "Ana", users.RoleUser)

	assert.NotEqual(t, uuid.Nil, u.ID)
	assert.False(t, u.CreatedAt.IsZero())
}

// El repositorio traduce el 23505 a un conflicto con mensaje propio, en vez de
// dejar el genérico de database.Translate.
func TestRepoCreateDetectaCorreoDuplicado(t *testing.T) {
	r := repositorio(t)
	insertar(t, r, "repe@ejemplo.com", "Uno", users.RoleUser)

	err := r.Create(context.Background(), &users.User{
		Email:        "repe@ejemplo.com",
		Name:         "Dos",
		PasswordHash: "x",
		Role:         users.RoleUser,
	})

	require.Error(t, err)
	e := errs.From(err)
	assert.Equal(t, http.StatusConflict, e.Kind.Status())
	assert.Equal(t, "email_taken", e.Code)
	assert.Equal(t, "ese correo ya está registrado", e.Message)
}

// Solo Postgres sabe que su índice funcional sobre LOWER(email) hace estas dos
// direcciones equivalentes. Ningún doble de prueba lo habría detectado.
func TestRepoElCorreoEsInsensibleAMayusculas(t *testing.T) {
	r := repositorio(t)
	insertar(t, r, "Ana@Ejemplo.com", "Ana", users.RoleUser)

	err := r.Create(context.Background(), &users.User{
		Email:        "ana@ejemplo.com",
		Name:         "Otra Ana",
		PasswordHash: "x",
		Role:         users.RoleUser,
	})

	assert.Equal(t, http.StatusConflict, errs.From(err).Kind.Status())
}

// ─── Búsquedas ────────────────────────────────────────────────────────────

func TestRepoByEmailIgnoraMayusculasYEspacios(t *testing.T) {
	r := repositorio(t)
	original := insertar(t, r, "ana@ejemplo.com", "Ana", users.RoleUser)

	encontrado, err := r.ByEmail(context.Background(), "  ANA@Ejemplo.COM  ")

	require.NoError(t, err)
	assert.Equal(t, original.ID, encontrado.ID)
}

func TestRepoByIDInexistenteDevuelve404(t *testing.T) {
	r := repositorio(t)

	_, err := r.ByID(context.Background(), uuid.New())

	assert.Equal(t, http.StatusNotFound, errs.From(err).Kind.Status())
}

// ─── Listado, filtros y orden ─────────────────────────────────────────────

func sembrar(t *testing.T, r *users.Repository) {
	t.Helper()
	insertar(t, r, "carlos@ejemplo.com", "Carlos", users.RoleUser)
	insertar(t, r, "ana@ejemplo.com", "Ana", users.RoleAdmin)
	insertar(t, r, "beatriz@ejemplo.com", "Beatriz", users.RoleUser)
}

func primeraPagina() httpx.Pagination {
	return httpx.Pagination{Page: 1, PerPage: 20}
}

func TestRepoListDevuelveTodos(t *testing.T) {
	r := repositorio(t)
	sembrar(t, r)

	lista, total, err := r.List(context.Background(), users.Filter{}, primeraPagina())

	require.NoError(t, err)
	assert.Len(t, lista, 3)
	assert.Equal(t, int64(3), total)
}

func TestRepoListFiltraPorRol(t *testing.T) {
	r := repositorio(t)
	sembrar(t, r)

	lista, total, err := r.List(context.Background(), users.Filter{Role: users.RoleAdmin}, primeraPagina())

	require.NoError(t, err)
	require.Len(t, lista, 1)
	assert.Equal(t, "Ana", lista[0].Name)
	// El total debe ser el de los FILTRADOS, no el de la tabla. Es el fallo
	// clásico del paginador: 3 páginas anunciadas para 1 resultado.
	assert.Equal(t, int64(1), total)
}

func TestRepoListBuscaEnNombreYCorreo(t *testing.T) {
	r := repositorio(t)
	sembrar(t, r)

	porNombre, _, err := r.List(context.Background(), users.Filter{Search: "beatr"}, primeraPagina())
	require.NoError(t, err)
	assert.Len(t, porNombre, 1)

	porCorreo, _, err := r.List(context.Background(), users.Filter{Search: "carlos@"}, primeraPagina())
	require.NoError(t, err)
	assert.Len(t, porCorreo, 1)
}

func TestRepoListBuscaSinDistinguirMayusculas(t *testing.T) {
	r := repositorio(t)
	sembrar(t, r)

	lista, _, err := r.List(context.Background(), users.Filter{Search: "ANA"}, primeraPagina())

	require.NoError(t, err)
	assert.NotEmpty(t, lista, "ILIKE debería encontrarla")
}

// Sin escapar los comodines, buscar "%" devolvería la tabla entera.
func TestRepoListEscapaLosComodinesDeLike(t *testing.T) {
	r := repositorio(t)
	sembrar(t, r)

	lista, total, err := r.List(context.Background(), users.Filter{Search: "%"}, primeraPagina())

	require.NoError(t, err)
	assert.Empty(t, lista, "el % debe buscarse literalmente, no como comodín")
	assert.Equal(t, int64(0), total)
}

func TestRepoListOrdena(t *testing.T) {
	r := repositorio(t)
	sembrar(t, r)

	casos := []struct {
		sort    string
		primero string
		ultimo  string
	}{
		{"name", "Ana", "Carlos"},
		{"-name", "Carlos", "Ana"},
		{"email", "Ana", "Carlos"},
		{"-email", "Carlos", "Ana"},
	}

	for _, c := range casos {
		t.Run(c.sort, func(t *testing.T) {
			lista, _, err := r.List(context.Background(), users.Filter{Sort: c.sort}, primeraPagina())

			require.NoError(t, err)
			require.Len(t, lista, 3)
			assert.Equal(t, c.primero, lista[0].Name)
			assert.Equal(t, c.ultimo, lista[2].Name)
		})
	}
}

// Una clave de ordenación desconocida cae en el orden por defecto en vez de
// fallar. Es lo que impide que un ?sort=; DROP TABLE users llegue al SQL: solo
// las claves de la lista blanca producen SQL, y ese SQL lo escribimos nosotros.
func TestRepoListIgnoraUnaOrdenacionDesconocida(t *testing.T) {
	r := repositorio(t)
	sembrar(t, r)

	lista, _, err := r.List(context.Background(),
		users.Filter{Sort: "email; DROP TABLE users"}, primeraPagina())

	require.NoError(t, err)
	assert.Len(t, lista, 3, "la tabla debería seguir intacta")
}

func TestRepoListPagina(t *testing.T) {
	r := repositorio(t)
	sembrar(t, r)

	pagina2 := httpx.Pagination{Page: 2, PerPage: 2}
	lista, total, err := r.List(context.Background(), users.Filter{Sort: "name"}, pagina2)

	require.NoError(t, err)
	assert.Len(t, lista, 1, "de 3 usuarios, la segunda página de 2 tiene 1")
	assert.Equal(t, int64(3), total, "el total es el global, no el de la página")
	assert.Equal(t, "Carlos", lista[0].Name)
}

func TestRepoListVacioDevuelveSliceNoNil(t *testing.T) {
	r := repositorio(t)

	lista, total, err := r.List(context.Background(), users.Filter{}, primeraPagina())

	require.NoError(t, err)
	assert.NotNil(t, lista, "debe ser [] y no null al serializarse")
	assert.Equal(t, int64(0), total)
}

// ─── Update y Delete ──────────────────────────────────────────────────────

// El Select del Update existe para esto: sin él, GORM escribiría todas las
// columnas y un password_hash vacío borraría la contraseña del usuario.
func TestRepoUpdateNoTocaElHashDeLaContraseña(t *testing.T) {
	r := repositorio(t)
	u := insertar(t, r, "ana@ejemplo.com", "Ana", users.RoleUser)
	hashOriginal := u.PasswordHash

	u.Name = "Ana María"
	u.PasswordHash = "" // simula un struct al que se le perdió el hash
	require.NoError(t, r.Update(context.Background(), u))

	recuperado, err := r.ByID(context.Background(), u.ID)
	require.NoError(t, err)
	assert.Equal(t, "Ana María", recuperado.Name)
	assert.Equal(t, hashOriginal, recuperado.PasswordHash, "el hash debería seguir intacto")
}

func TestRepoUpdateDeUnUsuarioInexistenteDevuelve404(t *testing.T) {
	r := repositorio(t)

	err := r.Update(context.Background(), &users.User{
		Base: database.Base{ID: uuid.New()},
		Name: "Fantasma",
		Role: users.RoleUser,
	})

	assert.Equal(t, http.StatusNotFound, errs.From(err).Kind.Status())
}

func TestRepoDelete(t *testing.T) {
	r := repositorio(t)
	u := insertar(t, r, "ana@ejemplo.com", "Ana", users.RoleUser)

	require.NoError(t, r.Delete(context.Background(), u.ID))

	_, err := r.ByID(context.Background(), u.ID)
	assert.Equal(t, http.StatusNotFound, errs.From(err).Kind.Status())
}

// GORM no considera un error borrar cero filas. Sin la comprobación de
// RowsAffected, esto devolvería 204 y el cliente creería que borró algo.
func TestRepoDeleteDeUnUsuarioInexistenteDevuelve404(t *testing.T) {
	r := repositorio(t)

	err := r.Delete(context.Background(), uuid.New())

	assert.Equal(t, http.StatusNotFound, errs.From(err).Kind.Status())
}
