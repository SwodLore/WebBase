package database_test

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SwodLore/web-base/core/database"
	"github.com/SwodLore/web-base/core/database/dbtest"
	"github.com/SwodLore/web-base/core/errs"
)

// usuario es un modelo mínimo sobre la tabla que creó la migración 000001.
// El módulo completo llega en la fase 5; aquí solo sirve para ejercitar la
// capa de persistencia.
type usuario struct {
	database.Base
	Email        string
	PasswordHash string
	Name         string
	Role         string
}

func (usuario) TableName() string { return "users" }

func nuevoUsuario(email string) *usuario {
	return &usuario{
		Email:        email,
		PasswordHash: "hash-de-prueba",
		Name:         "Prueba",
		Role:         "user",
	}
}

func preparar(t *testing.T) *database.DB {
	t.Helper()
	db := dbtest.New(t)
	dbtest.Truncate(t, db, "users")
	return db
}

// ─── Modelo base ──────────────────────────────────────────────────────────

func TestBaseGeneraUUIDv7AlCrear(t *testing.T) {
	db := preparar(t)
	ctx := context.Background()

	u := nuevoUsuario("uuid@ejemplo.com")
	require.NoError(t, db.Session(ctx).Create(u).Error)

	assert.NotEqual(t, uuid.Nil, u.ID, "el hook BeforeCreate debería haberlo rellenado")
	assert.Equal(t, uuid.Version(7), u.ID.Version(), "debe ser v7, no v4: un ID aleatorio fragmenta el índice")
	assert.False(t, u.CreatedAt.IsZero())
}

// La ventaja práctica del v7: al llevar la marca de tiempo en los bits altos,
// ordenar por ID equivale a ordenar por antigüedad, y las inserciones caen
// siempre al final del índice.
func TestLosUUIDv7SonCrecientes(t *testing.T) {
	db := preparar(t)
	ctx := context.Background()

	var anteriores []uuid.UUID
	for i := range 5 {
		u := nuevoUsuario(string(rune('a'+i)) + "@ejemplo.com")
		require.NoError(t, db.Session(ctx).Create(u).Error)
		anteriores = append(anteriores, u.ID)
	}

	for i := 1; i < len(anteriores); i++ {
		assert.Greater(t, anteriores[i].String(), anteriores[i-1].String(),
			"cada ID debería ordenar después del anterior")
	}
}

func TestBaseRespetaUnIDYaAsignado(t *testing.T) {
	db := preparar(t)
	ctx := context.Background()

	fijo := uuid.MustParse("01890a5d-ac96-774b-bcce-b302099a8057")
	u := nuevoUsuario("fijo@ejemplo.com")
	u.ID = fijo

	require.NoError(t, db.Session(ctx).Create(u).Error)
	assert.Equal(t, fijo, u.ID, "no debe pisar un ID puesto a propósito")
}

// ─── Traducción de errores ────────────────────────────────────────────────

func TestTranslateNoEncontrado(t *testing.T) {
	db := preparar(t)
	ctx := context.Background()

	var u usuario
	err := db.Session(ctx).First(&u, "id = ?", uuid.New()).Error

	traducido := database.Translate(err, "usuario")

	assert.Equal(t, http.StatusNotFound, errs.From(traducido).Kind.Status())
	assert.Equal(t, "usuario no encontrado", errs.From(traducido).Message)
}

func TestTranslateViolacionDeUnicidad(t *testing.T) {
	db := preparar(t)
	ctx := context.Background()

	require.NoError(t, db.Session(ctx).Create(nuevoUsuario("repe@ejemplo.com")).Error)

	err := db.Session(ctx).Create(nuevoUsuario("repe@ejemplo.com")).Error
	require.Error(t, err)

	assert.True(t, database.IsUniqueViolation(err))
	assert.Equal(t, "users_email_key", database.ConstraintName(err))

	traducido := database.Translate(err, "usuario")
	e := errs.From(traducido)

	assert.Equal(t, http.StatusConflict, e.Kind.Status())
	// El mensaje es genérico a propósito: decir qué correo está repetido
	// convierte el registro en un detector de cuentas.
	assert.NotContains(t, e.Message, "repe@ejemplo.com")
}

// El índice va sobre LOWER(email), así que dos direcciones que solo difieren en
// mayúsculas son la misma. Esto no lo detecta ningún mock: solo Postgres sabe
// cómo se comporta su propio índice funcional.
func TestElCorreoEsInsensibleAMayusculas(t *testing.T) {
	db := preparar(t)
	ctx := context.Background()

	require.NoError(t, db.Session(ctx).Create(nuevoUsuario("Ana@Ejemplo.com")).Error)

	err := db.Session(ctx).Create(nuevoUsuario("ana@ejemplo.com")).Error

	require.Error(t, err, "debería chocar con el índice sobre LOWER(email)")
	assert.True(t, database.IsUniqueViolation(err))
}

func TestTranslateViolacionDeCheck(t *testing.T) {
	db := preparar(t)
	ctx := context.Background()

	u := nuevoUsuario("rol@ejemplo.com")
	u.Role = "superadmin" // la constraint solo admite 'user' y 'admin'

	err := db.Session(ctx).Create(u).Error
	require.Error(t, err)

	traducido := database.Translate(err, "usuario")
	assert.Equal(t, http.StatusUnprocessableEntity, errs.From(traducido).Kind.Status())
}

func TestTranslateRespetaLosErroresDeDominio(t *testing.T) {
	original := errs.Forbidden("no eres el dueño")

	traducido := database.Translate(original, "usuario")

	assert.Same(t, original, traducido, "un error de dominio no debe reenvolverse")
}

func TestTranslateDevuelveNilConNil(t *testing.T) {
	assert.NoError(t, database.Translate(nil, "usuario"))
}

// Un context cancelado significa casi siempre que el cliente se fue, no que el
// servidor esté roto. Registrarlo como 500 llena el log de falsos positivos.
func TestTranslateContextCancelado(t *testing.T) {
	traducido := database.Translate(context.Canceled, "usuario")

	assert.Equal(t, http.StatusBadRequest, errs.From(traducido).Kind.Status())
}

// ─── Transacciones ────────────────────────────────────────────────────────

func TestTxConfirmaSiTodoVaBien(t *testing.T) {
	db := preparar(t)
	ctx := context.Background()

	err := db.Tx(ctx, func(ctx context.Context) error {
		if err := db.Session(ctx).Create(nuevoUsuario("uno@ejemplo.com")).Error; err != nil {
			return err
		}
		return db.Session(ctx).Create(nuevoUsuario("dos@ejemplo.com")).Error
	})
	require.NoError(t, err)

	var total int64
	require.NoError(t, db.Session(ctx).Model(&usuario{}).Count(&total).Error)
	assert.Equal(t, int64(2), total)
}

// El test que justifica todo el mecanismo: si el segundo insert falla, el
// primero tampoco debe quedar.
func TestTxRevierteTodoSiAlgoFalla(t *testing.T) {
	db := preparar(t)
	ctx := context.Background()

	fallo := errors.New("algo salió mal a mitad")

	err := db.Tx(ctx, func(ctx context.Context) error {
		if err := db.Session(ctx).Create(nuevoUsuario("primero@ejemplo.com")).Error; err != nil {
			return err
		}
		return fallo
	})

	require.ErrorIs(t, err, fallo, "el error debe propagarse tal cual")

	var total int64
	require.NoError(t, db.Session(ctx).Model(&usuario{}).Count(&total).Error)
	assert.Equal(t, int64(0), total, "el primer insert debería haberse revertido")
}

// Si el error se reenvolviera como genérico, un errs.NotFound dentro de una
// transacción acabaría siendo un 500 en vez de un 404.
func TestTxConservaLaCategoriaDelError(t *testing.T) {
	db := preparar(t)
	ctx := context.Background()

	err := db.Tx(ctx, func(ctx context.Context) error {
		return errs.NotFound("usuario")
	})

	assert.Equal(t, http.StatusNotFound, errs.From(err).Kind.Status())
}

// Session(ctx) debe devolver la transacción cuando la hay. Es lo que permite
// que un repositorio funcione igual dentro y fuera de una transacción sin
// recibir ningún parámetro extra.
func TestSessionDevuelveLaTransaccionDelContext(t *testing.T) {
	db := preparar(t)
	ctx := context.Background()

	assert.False(t, database.InTx(ctx))

	require.NoError(t, db.Tx(ctx, func(ctx context.Context) error {
		assert.True(t, database.InTx(ctx), "dentro de Tx el context debe llevar la transacción")

		// La escritura aún no está confirmada: una sesión de FUERA no la ve.
		require.NoError(t, db.Session(ctx).Create(nuevoUsuario("aislado@ejemplo.com")).Error)

		var desdeFuera int64
		require.NoError(t, db.Session(context.Background()).Model(&usuario{}).Count(&desdeFuera).Error)
		assert.Equal(t, int64(0), desdeFuera, "sin confirmar, nadie de fuera debería verlo")

		return nil
	}))

	var trasConfirmar int64
	require.NoError(t, db.Session(ctx).Model(&usuario{}).Count(&trasConfirmar).Error)
	assert.Equal(t, int64(1), trasConfirmar)
}

// Anidar Tx se une a la transacción existente en lugar de abrir otra.
func TestTxAnidadaSeUneALaExistente(t *testing.T) {
	db := preparar(t)
	ctx := context.Background()

	fallo := errors.New("falla al final")

	err := db.Tx(ctx, func(ctx context.Context) error {
		if err := db.Tx(ctx, func(ctx context.Context) error {
			return db.Session(ctx).Create(nuevoUsuario("anidado@ejemplo.com")).Error
		}); err != nil {
			return err
		}
		// La interior "terminó bien", pero la exterior falla: como es una sola
		// transacción, se revierte todo. Es justo lo que se busca evitando
		// SAVEPOINTs.
		return fallo
	})

	require.ErrorIs(t, err, fallo)

	var total int64
	require.NoError(t, db.Session(ctx).Model(&usuario{}).Count(&total).Error)
	assert.Equal(t, int64(0), total)
}

// ─── Salud y pool ─────────────────────────────────────────────────────────

// *database.DB satisface health.Checker sin importar el paquete health.
func TestDBSatisfaceElContratoDeSalud(t *testing.T) {
	db := preparar(t)

	assert.Equal(t, "database", db.Name())
	assert.NoError(t, db.Check(context.Background()))
}

// Fresh y no New: este test CIERRA la conexión, y la de New la comparten todos
// los tests del paquete. Cerrarla dejaría inservible lo que venga detrás.
func TestCheckFallaConLaConexionCerrada(t *testing.T) {
	db := dbtest.Fresh(t)
	require.NoError(t, db.Close())

	assert.Error(t, db.Check(context.Background()))
}

func TestPoolAplicaLosLimitesConfigurados(t *testing.T) {
	db := preparar(t)

	// dbtest abre con MaxOpenConns: 5.
	assert.Equal(t, 5, db.Stats().MaxOpenConnections)
}
