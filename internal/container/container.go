// Package container construye la aplicación.
//
// Es el equivalente al sistema de inyección de dependencias de NestJS, con una
// diferencia que lo cambia todo: aquí no hay contenedor mágico, hay una función
// que llama a constructores en orden. Nest resuelve el grafo en tiempo de
// ejecución leyendo decoradores por reflexión; esto lo resuelve el compilador.
//
// Lo que se pierde: no puedes añadir un provider y olvidarte del cableado.
// Lo que se gana:
//
//   - Si falta una dependencia, no compila. No hay pánicos al arrancar ni
//     errores de "cannot resolve dependency" en producción.
//   - El orden de construcción es el orden de las líneas. Se lee de arriba
//     abajo, sin adivinar.
//   - Ir a la definición de cualquier dependencia es un clic, no una búsqueda
//     por el nombre del token.
//
// Este archivo es el índice real de la aplicación: todo lo que existe en
// runtime aparece aquí.
package container

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/SwodLore/web-base/core/database"
	"github.com/SwodLore/web-base/core/middleware"
	"github.com/SwodLore/web-base/core/module"
	"github.com/SwodLore/web-base/core/password"
	"github.com/SwodLore/web-base/core/ratelimit"
	"github.com/SwodLore/web-base/core/router"
	"github.com/SwodLore/web-base/core/token"
	"github.com/SwodLore/web-base/internal/config"
	"github.com/SwodLore/web-base/internal/modules/auth"
	"github.com/SwodLore/web-base/internal/modules/health"
	"github.com/SwodLore/web-base/internal/modules/openapi"
	"github.com/SwodLore/web-base/internal/modules/users"
	"github.com/SwodLore/web-base/migrations"
)

// Container reúne las dependencias vivas de la aplicación.
//
// Expone solo lo que main necesita —el Handler— y guarda el resto para poder
// liberarlo al apagar.
type Container struct {
	// Handler es la aplicación entera, lista para servir.
	Handler http.Handler

	log *slog.Logger

	// closers son las funciones de limpieza, en orden de creación.
	closers []closer
}

type closer struct {
	name string
	fn   func() error
}

// New construye la aplicación completa.
//
// Las secciones están separadas a propósito y su orden no es cosmético: cada
// capa solo puede depender de las anteriores. Si alguna vez necesitas mover una
// línea hacia arriba, es señal de que una dependencia va en el sentido
// equivocado.
func New(ctx context.Context, cfg *config.Config, log *slog.Logger) (*Container, error) {
	c := &Container{log: log}

	// ─── Infraestructura ──────────────────────────────────────────────
	// Lo que habla con el mundo exterior: base de datos, caché, colas.
	// Es lo primero porque todo lo demás depende de ello, y lo único que
	// puede fallar al construirse.
	db, err := database.Open(ctx, database.Config{
		DSN:                cfg.DB.DSN(),
		MaxOpenConns:       cfg.DB.MaxOpenConns,
		MaxIdleConns:       cfg.DB.MaxIdleConns,
		ConnMaxLifetime:    cfg.DB.ConnMaxLifetime,
		ConnMaxIdleTime:    cfg.DB.ConnMaxIdleTime,
		SlowQueryThreshold: cfg.DB.SlowQueryThreshold,
		LogQueries:         cfg.DB.LogQueries,
	}, log)
	if err != nil {
		return c.fail(err)
	}
	c.onClose("base de datos", db.Close)

	// Las migraciones van aquí, antes de construir nada que use el esquema.
	// Si fallan, el proceso no arranca: es preferible a servir peticiones
	// contra una base de datos a medio migrar.
	if cfg.DB.AutoMigrate {
		if err := database.Migrate(db.SQL(), migrations.FS, log); err != nil {
			return c.fail(err)
		}
	}

	// Los limitadores llevan una goroutine de limpieza dentro, así que hay que
	// pararlos al apagar. Son los primeros usuarios de onClose.
	//
	// Dos por separado y no uno compartido: si compartieran cubo, las peticiones
	// normales de un usuario le irían gastando la cuota de login, y bastaría con
	// navegar mucho para no poder iniciar sesión.
	var generalLimiter, authLimiter middleware.Limiter
	if cfg.RateLimit.Enabled {
		general := ratelimit.New(cfg.RateLimit.PerMinute, cfg.RateLimit.Burst, cfg.RateLimit.TTL)
		c.onClose("limitador general", general.Close)
		generalLimiter = general

		autenticacion := ratelimit.New(cfg.RateLimit.AuthPerMinute, cfg.RateLimit.AuthBurst, cfg.RateLimit.TTL)
		c.onClose("limitador de autenticación", autenticacion.Close)
		authLimiter = autenticacion
	}

	// ─── Utilidades compartidas ───────────────────────────────────────
	// Sin estado propio y sin dependencias. Se construyen una vez y las
	// comparten todos los servicios que las necesiten.
	hasher := password.Bcrypt{Cost: cfg.Security.BcryptCost}

	// El emisor de tokens falla si la clave es demasiado corta. Fallar aquí, al
	// arrancar, es preferible a descubrir en producción que la autenticación se
	// puede falsificar.
	jwt, err := token.NewJWT(
		cfg.Security.JWTSecret,
		cfg.Security.JWTIssuer,
		cfg.Security.AccessTokenTTL,
	)
	if err != nil {
		return c.fail(err)
	}

	// ─── Repositorios ─────────────────────────────────────────────────
	// Traducen entre el dominio y el almacenamiento. Dependen de la
	// infraestructura y de nada más.
	userRepo := users.NewRepository(db)
	tokenRepo := auth.NewRepository(db)

	// ─── Servicios ────────────────────────────────────────────────────
	// La lógica de negocio. Reciben interfaces, nunca la conexión a la base
	// de datos.
	//
	// Aquí se ve el valor del cableado explícito: *users.Repository satisface
	// users.Store y password.Bcrypt satisface users.Hasher, y si alguno dejara
	// de hacerlo esta línea no compilaría. Un contenedor por reflexión lo
	// descubriría al arrancar, en producción.
	userSvc := users.NewService(userRepo, hasher)

	// auth reutiliza el service de users en vez de su repositorio: crear una
	// cuenta implica normalizar el correo, cifrar la contraseña y asignar el
	// rol por defecto, y esas reglas ya viven allí.
	authSvc := auth.NewService(
		userSvc,
		tokenRepo,
		hasher,
		jwt,
		db, // *database.DB satisface auth.TxManager
		cfg.Security.RefreshTokenTTL,
	)

	// ─── Módulos ──────────────────────────────────────────────────────
	// La capa HTTP. Es el índice de features de la aplicación.
	modules := []module.Module{
		// Aquí se cierra el círculo del patrón de la fase 3: *database.DB
		// satisface health.Checker porque tiene Name() y Check(), sin importar
		// el paquete health ni saber que existe.
		health.New(db),

		// jwt se pasa a los módulos que protegen rutas: es su Verifier.
		auth.NewModule(auth.NewHandler(authSvc), jwt, authLimiter),
		users.NewModule(users.NewHandler(userSvc), jwt),
	}

	if cfg.HTTP.Docs {
		if cfg.IsProduction() {
			log.Warn("la documentación interactiva está expuesta en /swagger; " +
				"desactívala con HTTP_DOCS=false si la API no es pública")
		}
		modules = append(modules, openapi.New())
	}

	r := router.New(router.Options{
		Logger:            log,
		CORSOrigins:       cfg.HTTP.CORSOrigins,
		TrustProxyHeaders: cfg.HTTP.TrustProxy,
		RequestTimeout:    cfg.HTTP.RequestTimeout,
		MaxBodyBytes:      cfg.HTTP.MaxBodyBytes,
		HSTS:              cfg.HTTP.HSTS,
		RateLimiter:       generalLimiter,
	})
	router.Mount(r, log, modules...)

	c.Handler = r

	return c, nil
}

// onClose registra una función de limpieza.
//
// El nombre es para el log: si el cierre falla, quieres saber cuál falló.
func (c *Container) onClose(name string, fn func() error) {
	c.closers = append(c.closers, closer{name: name, fn: fn})
}

// fail cierra lo que ya se hubiera abierto y devuelve el error.
//
// Es fácil pasar esto por alto: si New falla a mitad, quien llama recibe un
// error y un *Container nil, así que nadie tiene una referencia con la que
// cerrar el pool que sí llegó a abrirse. Se queda abierto hasta que muera el
// proceso. Con esta función, cada retorno de error del constructor libera lo
// anterior.
func (c *Container) fail(err error) (*Container, error) {
	if cerr := c.Close(); cerr != nil {
		c.log.Error("error al limpiar tras un arranque fallido", slog.Any("error", cerr))
	}
	return nil, err
}

// Close libera los recursos en orden inverso al de creación.
//
// El orden inverso importa: si la caché se construyó usando la conexión a la
// base de datos, cerrar la base de datos primero deja a la caché cerrando sobre
// algo que ya no existe. Es la misma razón por la que los defer de Go se
// ejecutan en LIFO.
//
// No se detiene en el primer fallo: un error cerrando la caché no debe impedir
// que se cierre la base de datos. Los errores se acumulan y se devuelven todos
// juntos con errors.Join.
func (c *Container) Close() error {
	var problems []error

	for i := len(c.closers) - 1; i >= 0; i-- {
		cl := c.closers[i]

		if err := cl.fn(); err != nil {
			problems = append(problems, err)
			c.log.Error("error al cerrar", slog.String("recurso", cl.name), slog.Any("error", err))
			continue
		}

		c.log.Debug("recurso cerrado", slog.String("recurso", cl.name))
	}

	// Join devuelve nil si el slice está vacío, así que el caso normal
	// —todo cerró bien— no necesita un if.
	return errors.Join(problems...)
}
