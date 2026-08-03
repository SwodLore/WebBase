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
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SwodLore/web-base/core/database"
	"github.com/SwodLore/web-base/migrations"
)

// RequiredEnv es la variable que convierte "saltar" en "fallar".
//
// Sin ella, un test de integración que no encuentra Postgres se salta, y eso es
// lo correcto en una máquina de desarrollo: `go test ./...` debe funcionar sin
// montar nada. Pero en CI ese mismo comportamiento es peligroso: la suite pasa
// en verde sin haber ejecutado ni uno solo de los tests que de verdad prueban
// el SQL, y nadie se entera.
//
// Por eso CI la define. Es la diferencia entre "los tests pasan" y "los tests
// se ejecutaron y pasan".
const RequiredEnv = "TEST_DB_REQUIRED"

// Required indica si los tests de integración son obligatorios.
func Required() bool { return os.Getenv(RequiredEnv) != "" }

// La conexión se comparte dentro de cada paquete de test.
//
// `go test ./...` ejecuta cada paquete en su PROPIO PROCESO, y varios a la vez.
// Un sync.Once a nivel de paquete abre entonces exactamente un pool por
// paquete, en lugar de uno por cada llamada a New —que era lo que ocurría antes
// y significaba decenas de pools abiertos a la vez.
var (
	una         sync.Once
	compartida  *database.DB
	errApertura error
)

// New devuelve la conexión con la base de datos de pruebas de ESTE paquete.
//
// Cada paquete de test usa su propia base de datos, creada al vuelo. No es un
// lujo: los paquetes se ejecutan en paralelo, y todos empiezan haciendo TRUNCATE.
// Compartiendo base, un paquete vacía la tabla mientras otro está a mitad de un
// test, y los fallos que salen son intermitentes y desconcertantes.
//
// La alternativa habitual —`go test -p 1` para serializar— también funciona,
// pero deja roto el comando que la gente escribe de verdad, que es
// `go test ./...`. Una base por paquete lo arregla en el sitio correcto.
func New(t *testing.T) *database.DB {
	t.Helper()

	una.Do(func() { compartida, errApertura = abrir() })

	if errApertura != nil {
		Skip(t, errApertura)
	}
	return compartida
}

// Fresh abre una conexión NUEVA y solo para este test, y la cierra al terminar.
//
// Para los pocos tests que manipulan la conexión misma —cerrarla, agotar el
// pool—. Usar la compartida ahí dejaría inservible el resto del paquete.
func Fresh(t *testing.T) *database.DB {
	t.Helper()

	db, err := conectar(nombreBase())
	if err != nil {
		Skip(t, err)
	}

	t.Cleanup(func() { _ = db.Close() })
	return db
}

// Name es el nombre de la base de datos de este paquete de test.
//
// Lo necesitan los helpers que construyen su propia configuración —apptest, los
// tests del container— para apuntar a la MISMA base que abre New. Si cada uno
// usara la suya, el test vaciaría una tabla y la aplicación leería otra.
func Name() string { return nombreBase() }

// Skip salta el test por falta de base de datos, o lo falla si son obligatorios.
func Skip(t *testing.T, err error) {
	t.Helper()

	msg := "sin base de datos de pruebas disponible: %v\n" +
		"Para ejecutarlos:  make db-up  (o createdb webbase_test)"

	if Required() {
		t.Fatalf("%s está definida, así que esto es un fallo, no un salto.\n"+msg, RequiredEnv, err)
	}

	t.Skipf(msg, err)
}

// Truncate vacía las tablas indicadas.
//
// TRUNCATE y no DELETE: es mucho más rápido y reinicia las secuencias. RESTART
// IDENTITY CASCADE arrastra las tablas que dependan por clave foránea.
//
// Se llama al EMPEZAR y no al terminar: si un test falla, así puedes inspeccionar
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

// ─── Interno ──────────────────────────────────────────────────────────────

// abrir crea la base de este paquete si hace falta, conecta y migra.
func abrir() (*database.DB, error) {
	nombre := nombreBase()

	if err := crearSiNoExiste(nombre); err != nil {
		return nil, err
	}

	db, err := conectar(nombre)
	if err != nil {
		return nil, err
	}

	if err := database.Migrate(db.SQL(), migrations.FS, loggerSilencioso()); err != nil {
		return nil, fmt.Errorf("aplicando migraciones en %s: %w", nombre, err)
	}

	return db, nil
}

// crearSiNoExiste conecta a la base de mantenimiento y crea la del paquete.
//
// CREATE DATABASE no admite IF NOT EXISTS ni puede ejecutarse dentro de una
// transacción, así que hay que comprobar antes y lanzarlo suelto. Funciona
// porque database.Open configura GORM con SkipDefaultTransaction.
func crearSiNoExiste(nombre string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	admin, err := database.Open(ctx, database.Config{
		DSN:          dsn(env("TEST_DB_NAME", "webbase_test")),
		MaxOpenConns: 1,
		MaxIdleConns: 1,
	}, loggerSilencioso())
	if err != nil {
		return err
	}
	defer func() { _ = admin.Close() }()

	if nombre == env("TEST_DB_NAME", "webbase_test") {
		return nil
	}

	var existe int64
	err = admin.Session(ctx).
		Raw("SELECT count(*) FROM pg_database WHERE datname = ?", nombre).
		Scan(&existe).Error
	if err != nil {
		return fmt.Errorf("consultando si existe %s: %w", nombre, err)
	}
	if existe > 0 {
		return nil
	}

	// El nombre no viene de fuera —lo derivamos del binario de test— así que
	// interpolarlo es seguro. Da igual: CREATE DATABASE no admite parámetros,
	// no hay otra forma.
	if err := admin.Session(ctx).Exec("CREATE DATABASE " + nombre).Error; err != nil {
		// Dos paquetes que arrancan a la vez pueden intentar crearla los dos.
		// El segundo choca, y eso no es un problema: ya está creada.
		if strings.Contains(err.Error(), "already exists") {
			return nil
		}
		return fmt.Errorf("creando %s: %w", nombre, err)
	}

	return nil
}

func conectar(nombre string) (*database.DB, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	return database.Open(ctx, database.Config{
		DSN:             dsn(nombre),
		MaxOpenConns:    5,
		MaxIdleConns:    2,
		ConnMaxLifetime: time.Minute,
	}, loggerSilencioso())
}

// nombreBase devuelve el nombre de la base de datos de este paquete.
//
// Se deriva del binario de test, que `go test` nombra según el paquete:
// ".../users.test" -> "webbase_test_users". Es estable entre ejecuciones —así
// la base se reutiliza en vez de recrearse cada vez— y distinto por paquete,
// que es lo que da el aislamiento.
func nombreBase() string {
	base := filepath.Base(os.Args[0])
	base = strings.TrimSuffix(base, ".exe")
	base = strings.TrimSuffix(base, ".test")

	var b strings.Builder
	for _, r := range strings.ToLower(base) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '_':
			b.WriteRune(r)
		default:
			b.WriteRune('_')
		}
	}

	sufijo := b.String()
	if sufijo == "" {
		// Ocurre si el test se ejecuta desde un binario con otro nombre.
		// Caer en la base común es peor que aislar, pero mejor que fallar.
		return env("TEST_DB_NAME", "webbase_test")
	}

	nombre := env("TEST_DB_NAME", "webbase_test") + "_" + sufijo

	// Los identificadores de PostgreSQL se truncan a 63 bytes, y truncarlos
	// nosotros evita que dos nombres largos acaben colisionando en silencio.
	if len(nombre) > 63 {
		nombre = nombre[:63]
	}

	return nombre
}

func dsn(base string) string {
	return fmt.Sprintf(
		"host=%s port=%s user=%s password=%s dbname=%s sslmode=disable TimeZone=UTC",
		env("TEST_DB_HOST", "localhost"),
		env("TEST_DB_PORT", "5432"),
		env("TEST_DB_USER", "webbase"),
		env("TEST_DB_PASSWORD", "root1234"),
		base,
	)
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// loggerSilencioso descarta la salida: en un test lo que importa son las
// aserciones, no el SQL. Si necesitas verlo, cambia io.Discard por os.Stdout.
func loggerSilencioso() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}
