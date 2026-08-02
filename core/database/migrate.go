package database

import (
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"

	"github.com/golang-migrate/migrate/v4"
	migratepg "github.com/golang-migrate/migrate/v4/database/postgres"
	"github.com/golang-migrate/migrate/v4/source/iofs"
)

// Migrate aplica las migraciones pendientes.
//
// Las migraciones son SQL versionado, no AutoMigrate de GORM. La diferencia no
// es de gusto:
//
//   - AutoMigrate compara el struct con la tabla y añade lo que falta. No sabe
//     renombrar una columna: ve una que sobra y otra que falta, así que crea la
//     nueva vacía y deja la vieja con los datos. Tampoco borra nada, ni tiene
//     vuelta atrás.
//   - Un archivo .sql versionado dice exactamente qué pasa y en qué orden, se
//     revisa en un pull request, y tiene su .down.sql para deshacerlo.
//
// El esquema es el activo más difícil de recuperar cuando se estropea. Merece
// ser explícito.
//
// fsys son las migraciones embebidas en el binario. Ir embebidas importa: el
// contenedor de producción lleva un único archivo, sin una carpeta de .sql que
// alguien pueda olvidar copiar.
func Migrate(db *sql.DB, fsys fs.FS, log *slog.Logger) error {
	source, err := iofs.New(fsys, ".")
	if err != nil {
		return fmt.Errorf("database: leyendo las migraciones: %w", err)
	}

	// WithInstance reutiliza el pool que ya tenemos en lugar de abrir una
	// conexión nueva con su propia cadena de conexión. Así no hay dos sitios
	// donde configurar credenciales que puedan divergir.
	driver, err := migratepg.WithInstance(db, &migratepg.Config{})
	if err != nil {
		return fmt.Errorf("database: preparando el driver de migraciones: %w", err)
	}

	m, err := migrate.NewWithInstance("iofs", source, "postgres", driver)
	if err != nil {
		return fmt.Errorf("database: preparando el migrador: %w", err)
	}

	// golang-migrate toma un advisory lock de Postgres antes de empezar. Por eso
	// es seguro que varias réplicas arranquen a la vez: la primera migra y las
	// demás esperan y se encuentran el trabajo hecho.
	err = m.Up()

	switch {
	case errors.Is(err, migrate.ErrNoChange):
		log.Info("migraciones al día")

	case err != nil:
		return fmt.Errorf("database: aplicando migraciones: %w", err)

	default:
		version, dirty, verr := m.Version()
		if verr != nil {
			return fmt.Errorf("database: leyendo la versión: %w", verr)
		}
		log.Info("migraciones aplicadas",
			slog.Uint64("version", uint64(version)),
			slog.Bool("dirty", dirty),
		)
	}

	// Un estado "dirty" significa que una migración se quedó a medias: falló
	// después de empezar a modificar el esquema. golang-migrate se niega a
	// seguir hasta que alguien mire qué pasó, y hace bien: aplicar la siguiente
	// sobre un esquema a medio migrar es cómo se pierden datos.
	if version, dirty, verr := m.Version(); verr == nil && dirty {
		return fmt.Errorf(
			"database: la migración %d quedó a medias; revisa el esquema y ejecuta `migrate force %d` cuando lo hayas arreglado",
			version, version-1,
		)
	}

	return nil
}
