// Package dbtest levanta una base de datos real para los tests de integración.
//
// Real, no un doble. Un mock de la base de datos no habría detectado ninguno de
// los problemas que estos tests sí detectan: que el índice único sea sobre
// LOWER(email), que Postgres devuelva el código 23505, que una migración se
// aplique, que una transacción revierta de verdad. Un mock solo confirma que el
// código hace lo que ya creías que hacía.
package dbtest

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"testing"
	"time"

	"github.com/SwodLore/web-base/core/database"
	"github.com/SwodLore/web-base/migrations"
)

// New abre una conexión con la base de datos de pruebas y aplica las
// migraciones.
//
// Si no hay base de datos disponible, salta el test en lugar de fallarlo. Es
// una decisión discutible y conviene entenderla: fallar obligaría a tener
// Postgres para ejecutar `go test ./...`, y saltar arriesga que estos tests
// pasen desapercibidos en CI. La contrapartida es que el CI debe comprobar que
// NO se saltan; hasta entonces, la salida de `go test -v` lo dice claramente.
func New(t *testing.T) *database.DB {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	db, err := database.Open(ctx, database.Config{
		DSN:             dsn(),
		MaxOpenConns:    5,
		MaxIdleConns:    2,
		ConnMaxLifetime: time.Minute,
	}, silentLogger())
	if err != nil {
		t.Skipf("sin base de datos de pruebas disponible (%v).\n"+
			"Para ejecutarlos: createdb webbase_test", err)
	}

	t.Cleanup(func() { _ = db.Close() })

	if err := database.Migrate(db.SQL(), migrations.FS, silentLogger()); err != nil {
		t.Fatalf("aplicando migraciones: %v", err)
	}

	return db
}

// Truncate vacía las tablas indicadas.
//
// TRUNCATE y no DELETE: es mucho más rápido y reinicia las secuencias. RESTART
// IDENTITY CASCADE arrastra las tablas que dependan por clave foránea, que es
// lo que se quiere entre tests.
//
// Se llama al empezar y no al terminar: si un test falla, así puedes inspeccionar
// los datos que dejó en lugar de encontrarte la tabla vacía.
func Truncate(t *testing.T, db *database.DB, tables ...string) {
	t.Helper()

	for _, table := range tables {
		q := fmt.Sprintf("TRUNCATE TABLE %s RESTART IDENTITY CASCADE", table)
		if err := db.Session(context.Background()).Exec(q).Error; err != nil {
			t.Fatalf("vaciando %s: %v", table, err)
		}
	}
}

// dsn construye la cadena de conexión de la base de pruebas.
//
// Cada valor se puede sobrescribir por entorno para que CI apunte a su propio
// Postgres sin tocar el código.
func dsn() string {
	return fmt.Sprintf(
		"host=%s port=%s user=%s password=%s dbname=%s sslmode=disable TimeZone=UTC",
		env("TEST_DB_HOST", "localhost"),
		env("TEST_DB_PORT", "5432"),
		env("TEST_DB_USER", "webbase"),
		env("TEST_DB_PASSWORD", "root1234"),
		env("TEST_DB_NAME", "webbase_test"),
	)
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// silentLogger descarta la salida: en un test lo que importa son las
// aserciones, no el SQL. Si necesitas verlo, cambia io.Discard por os.Stdout.
func silentLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}
