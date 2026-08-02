// Package database abre la conexión con PostgreSQL, la configura y traduce sus
// errores al dominio.
//
// Usa GORM sobre el driver pgx. La regla que sostiene el resto del proyecto:
// los repositorios usan este paquete, los servicios no. Un service que importe
// gorm es una señal de que la lógica de negocio se está mezclando con el
// almacenamiento.
package database

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

// Config son los parámetros de conexión y del pool.
//
// Tipo propio y no internal/config.DBConfig: core no conoce la configuración de
// la aplicación. main traduce entre ambos.
type Config struct {
	DSN string

	MaxOpenConns    int
	MaxIdleConns    int
	ConnMaxLifetime time.Duration
	ConnMaxIdleTime time.Duration

	SlowQueryThreshold time.Duration
	LogQueries         bool
}

// DB es la conexión con la base de datos.
//
// El *gorm.DB va sin exportar y se accede por Session(ctx). No es celo
// arquitectónico: es lo que hace que las transacciones funcionen solas. Si un
// repositorio se guardara el *gorm.DB directamente, sus consultas se
// ejecutarían fuera de cualquier transacción abierta, en silencio.
type DB struct {
	gorm *gorm.DB
	sql  *sql.DB
}

// Open abre la conexión, configura el pool y comprueba que responde.
func Open(ctx context.Context, cfg Config, log *slog.Logger) (*DB, error) {
	gormDB, err := gorm.Open(postgres.Open(cfg.DSN), &gorm.Config{
		Logger: newGormLogger(log, cfg.SlowQueryThreshold, cfg.LogQueries),

		// GORM pluraliza y pasa a snake_case: User -> "users". Se deja el
		// comportamiento por defecto porque es la convención de Postgres y
		// porque cambiarlo obliga a anotar cada modelo.
		NamingStrategy: schema.NamingStrategy{SingularTable: false},

		// Por defecto GORM envuelve CADA create/update/delete suelto en su
		// propia transacción, por si el modelo tiene asociaciones que guardar.
		// Desactivarlo ahorra un BEGIN y un COMMIT por operación —una mejora
		// medible— y no perdemos nada: cuando de verdad hace falta atomicidad
		// la pedimos explícitamente con Tx.
		SkipDefaultTransaction: true,

		// Sin esto, GORM ejecuta consultas al catálogo para averiguar el tipo de
		// cada columna la primera vez que ve un modelo. Con la caché, lo hace
		// una vez y no en cada arranque de una goroutine nueva.
		PrepareStmt: true,
	})
	if err != nil {
		return nil, fmt.Errorf("database: abriendo la conexión: %w", err)
	}

	// GORM no expone la configuración del pool: hay que bajar al *sql.DB que
	// tiene debajo. Sin este bloque el pool queda con los valores por defecto de
	// database/sql, que son "sin límite de conexiones abiertas" y 2 ociosas.
	// Sin límite significa que un pico de tráfico abre conexiones hasta agotar
	// el max_connections de Postgres, y ahí falla todo, no solo el exceso.
	sqlDB, err := gormDB.DB()
	if err != nil {
		return nil, fmt.Errorf("database: obteniendo el pool: %w", err)
	}

	sqlDB.SetMaxOpenConns(cfg.MaxOpenConns)
	sqlDB.SetMaxIdleConns(cfg.MaxIdleConns)
	sqlDB.SetConnMaxLifetime(cfg.ConnMaxLifetime)
	sqlDB.SetConnMaxIdleTime(cfg.ConnMaxIdleTime)

	db := &DB{gorm: gormDB, sql: sqlDB}

	// gorm.Open es perezoso: no abre ninguna conexión hasta la primera
	// consulta. Sin este ping, un host mal escrito o una contraseña incorrecta
	// no se detectarían al arrancar sino en la primera petición de un usuario.
	// Vale la pena fallar rápido y en el despliegue.
	if err := db.Check(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("database: la conexión no responde: %w", err)
	}

	log.Info("base de datos conectada",
		slog.Int("max_open_conns", cfg.MaxOpenConns),
		slog.Int("max_idle_conns", cfg.MaxIdleConns),
	)

	return db, nil
}

// Name identifica esta comprobación en el endpoint de salud.
//
// Junto con Check, hace que *DB satisfaga health.Checker sin importar el
// paquete health ni saber que existe. Es la regla de la fase 3 cerrando el
// círculo: el interface lo declara quien lo consume.
func (d *DB) Name() string { return "database" }

// Check comprueba que la base de datos responde.
func (d *DB) Check(ctx context.Context) error {
	return d.sql.PingContext(ctx)
}

// Close cierra el pool. Lo llama el Close del container.
func (d *DB) Close() error {
	return d.sql.Close()
}

// SQL expone el *sql.DB de debajo.
//
// Lo necesita el runner de migraciones, que trabaja con database/sql y no con
// GORM. No lo uses desde un repositorio: para eso está Session(ctx), que
// respeta las transacciones.
func (d *DB) SQL() *sql.DB { return d.sql }

// Stats devuelve el estado del pool: conexiones en uso, ociosas y esperas
// acumuladas.
//
// WaitCount creciendo sostenidamente es la señal inequívoca de que MaxOpenConns
// se queda corto: hay peticiones haciendo cola para conseguir una conexión.
func (d *DB) Stats() sql.DBStats { return d.sql.Stats() }
