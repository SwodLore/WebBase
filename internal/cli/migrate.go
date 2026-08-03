package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/golang-migrate/migrate/v4"
	migratepg "github.com/golang-migrate/migrate/v4/database/postgres"
	"github.com/golang-migrate/migrate/v4/source/iofs"

	"github.com/SwodLore/web-base/core/database"
	"github.com/SwodLore/web-base/internal/config"
	"github.com/SwodLore/web-base/migrations"
)

// Migrate ejecuta los subcomandos de migración.
func Migrate(out *strings.Builder, args []string, root string) error {
	if len(args) == 0 {
		return fmt.Errorf("falta el subcomando: up, down, status o create")
	}

	// create no toca la base de datos, así que no necesita conexión.
	if args[0] == "create" {
		if len(args) < 2 {
			return fmt.Errorf("uso: webbase migrate create <nombre>")
		}
		return crearMigracion(out, strings.Join(args[1:], "_"), root)
	}

	cfg, err := config.Load(filepath.Join(root, ".env"))
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	db, err := abrirBase(ctx, cfg)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()

	m, err := migrador(db)
	if err != nil {
		return err
	}
	defer func() { _, _ = m.Close() }()

	switch args[0] {
	case "up":
		return aplicar(out, m)
	case "down":
		return revertir(out, m, args[1:])
	case "status":
		return estado(out, m)
	case "force":
		return forzar(out, m, args[1:])
	default:
		return fmt.Errorf("subcomando desconocido: %q (up, down, status, create, force)", args[0])
	}
}

// forzar marca una versión como buena y limpia el estado sucio.
//
// Es el comando de emergencia, y el único que puede dejar el esquema y su
// registro descuadrados: NO ejecuta ni deshace nada, solo escribe un número.
// Se usa cuando una migración falló a mitad, has revisado el esquema a mano y
// sabes en qué versión está de verdad.
//
// Si le das una versión equivocada, la siguiente migración se aplicará sobre un
// esquema que no es el que espera.
func forzar(out *strings.Builder, m *migrate.Migrate, args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("uso: webbase migrate force <version>\n\n" +
			"Marca esa versión como aplicada y limpia el estado sucio.\n" +
			"No ejecuta ninguna migración: solo lo usa si ya has revisado el esquema.")
	}

	version, err := parseEntero(args[0])
	if err != nil || version < 0 {
		return fmt.Errorf("la versión debe ser un entero no negativo")
	}

	if err := m.Force(version); err != nil {
		return fmt.Errorf("forzando la versión %d: %w", version, err)
	}

	fmt.Fprintf(out, "Versión forzada a %d y estado sucio limpiado.\n", version)
	fmt.Fprintf(out, "\nComprueba que el esquema real coincide con esa versión antes de\n"+
		"aplicar la siguiente migración.\n")
	return nil
}

func migrador(db *database.DB) (*migrate.Migrate, error) {
	source, err := iofs.New(migrations.FS, ".")
	if err != nil {
		return nil, fmt.Errorf("leyendo las migraciones: %w", err)
	}

	driver, err := migratepg.WithInstance(db.SQL(), &migratepg.Config{})
	if err != nil {
		return nil, fmt.Errorf("preparando el driver: %w", err)
	}

	return migrate.NewWithInstance("iofs", source, "postgres", driver)
}

func aplicar(out *strings.Builder, m *migrate.Migrate) error {
	err := m.Up()

	if errors.Is(err, migrate.ErrNoChange) {
		fmt.Fprintln(out, "Ya está todo aplicado.")
		return nil
	}
	if err != nil {
		return fmt.Errorf("aplicando migraciones: %w", err)
	}

	version, _, _ := m.Version()
	fmt.Fprintf(out, "Migraciones aplicadas. Versión actual: %d\n", version)
	return nil
}

// revertir deshace la última migración, o las N que se indiquen.
//
// Pide el número explícito y no revierte todo por defecto: `migrate down` a
// secas, en otras herramientas, deshace el esquema ENTERO. Con datos delante
// eso es irreversible.
func revertir(out *strings.Builder, m *migrate.Migrate, args []string) error {
	pasos := 1
	if len(args) > 0 {
		n, err := parseEntero(args[0])
		if err != nil || n < 1 {
			return fmt.Errorf("el número de pasos debe ser un entero positivo")
		}
		pasos = n
	}

	antes, _, _ := m.Version()

	if err := m.Steps(-pasos); err != nil {
		if errors.Is(err, migrate.ErrNoChange) {
			fmt.Fprintln(out, "No hay nada que revertir.")
			return nil
		}
		return fmt.Errorf("revirtiendo: %w", err)
	}

	despues, _, _ := m.Version()
	fmt.Fprintf(out, "Revertidas %d migración(es): %d -> %d\n", pasos, antes, despues)
	return nil
}

func estado(out *strings.Builder, m *migrate.Migrate) error {
	version, dirty, err := m.Version()

	if errors.Is(err, migrate.ErrNilVersion) {
		fmt.Fprintln(out, "Sin migrar: la base de datos está vacía.")
		return nil
	}
	if err != nil {
		return fmt.Errorf("leyendo la versión: %w", err)
	}

	fmt.Fprintf(out, "Versión actual: %d\n", version)

	if dirty {
		// Una migración se quedó a medias. golang-migrate se niega a seguir
		// hasta que alguien mire qué pasó, y hace bien: aplicar la siguiente
		// sobre un esquema a medio migrar es cómo se pierden datos.
		fmt.Fprintf(out, `
⚠️  Estado SUCIO: la migración %d falló a mitad.

    golang-migrate se niega a seguir hasta que alguien mire qué pasó, y hace
    bien: aplicar la siguiente sobre un esquema a medio migrar es cómo se
    pierden datos.

    Revisa a mano cómo quedó el esquema. Cuando sepas en qué versión está de
    verdad, márcala con:

        webbase migrate force <version>
`, version)
	}

	return nil
}

// crearMigracion escribe el par .up.sql/.down.sql vacío con la numeración
// correcta.
func crearMigracion(out *strings.Builder, nombre, root string) error {
	nombre = Snake(strings.TrimSpace(nombre))
	if nombre == "" {
		return fmt.Errorf("el nombre no puede estar vacío")
	}

	version, err := siguienteVersion(root)
	if err != nil {
		return err
	}

	plantillas := map[string]string{
		"up": fmt.Sprintf("-- %s\n\n-- TODO: escribe aquí los cambios.\n", nombre),
		"down": fmt.Sprintf("-- Deshace %s.\n\n"+
			"-- TODO: escribe aquí cómo revertirlo.\n"+
			"-- Aunque no lo ejecutes en producción, es lo que te permite probar la\n"+
			"-- migración hacia adelante y hacia atrás en local antes de confiar en ella.\n", nombre),
	}

	for sufijo, contenido := range plantillas {
		ruta := filepath.Join(root, "migrations",
			fmt.Sprintf("%06d_%s.%s.sql", version, nombre, sufijo))

		if _, err := os.Stat(ruta); err == nil {
			return fmt.Errorf("%s ya existe", ruta)
		}
		if err := os.WriteFile(ruta, []byte(contenido), 0o644); err != nil {
			return fmt.Errorf("escribiendo %s: %w", ruta, err)
		}

		fmt.Fprintf(out, "  creado  migrations/%06d_%s.%s.sql\n", version, nombre, sufijo)
	}

	return nil
}

func abrirBase(ctx context.Context, cfg *config.Config) (*database.DB, error) {
	return database.Open(ctx, database.Config{
		DSN:          cfg.DB.DSN(),
		MaxOpenConns: 2,
		MaxIdleConns: 1,
	}, loggerCLI())
}

func parseEntero(s string) (int, error) {
	var n int
	_, err := fmt.Sscanf(s, "%d", &n)
	return n, err
}
