# WebBase — Plan de construcción

> ### 📌 Documento histórico — las 10 fases están completadas
>
> Este es el plan **tal y como se escribió antes de empezar**. Se conserva sin
> retocar para poder compararlo con el resultado; hubo tres desvíos, todos
> anotados en la bitácora.
>
> | Si buscas… | Ve a |
> |---|---|
> | Qué es el proyecto y cómo funciona | [../README.md](../README.md) |
> | Cómo trabajar en él | [../CLAUDE.md](../CLAUDE.md) |
> | Qué se construyó en cada fase y por qué | [BITACORA.md](BITACORA.md) |

Base opinada para APIs en Go. El objetivo: clonar, ejecutar dos comandos y tener
servidor, configuración, base de datos, migraciones, autenticación, validación,
manejo de errores, tests y documentación ya resueltos. Solo escribes features.

Inspirado en la ergonomía de NestJS, pero sin importar sus mecanismos: nada de
inyección de dependencias por reflexión, nada de magia en runtime.

## Decisiones tomadas

| Decisión | Elección | Por qué |
|---|---|---|
| Distribución | Híbrido: `core/` + app plantilla + CLI | Todo el código visible y editable; el core se puede extraer a su propio módulo más adelante |
| Router | chi | Compatible con `net/http` estándar, middleware componible |
| Persistencia | GORM (driver `postgres`, pgx por debajo) | Productividad alta; familiar viniendo de TypeORM/Prisma |
| Migraciones | golang-migrate con SQL versionado | `AutoMigrate` solo en desarrollo: no renombra, no borra, no revierte |
| Configuración | cleanenv + godotenv | Ya implementado |
| Logging | `slog` (stdlib) | Estructurado, sin dependencias |
| Auth | JWT (access + refresh) + bcrypt | |
| Validación | go-playground/validator | Vía tags de struct |
| Tests | testify + `httptest` + Postgres real | |

### La regla que sostiene el diseño

Los *services* nunca ven `*gorm.DB`. Hablan con interfaces de repositorio
definidas en el paquete que las consume. Esto mantiene los tests sin base de
datos, hace GORM reemplazable y evita que las consultas se filtren a la lógica
de negocio.

## Estructura objetivo

```
web-base/
├── cmd/
│   ├── api/main.go          # ~20 líneas: config, construir, arrancar
│   └── webbase/             # CLI: generadores, migraciones
├── core/                    # las tripas del framework
│   ├── server/              # ciclo de vida, graceful shutdown
│   ├── router/              # router base + cadena de middleware
│   ├── module/              # el contrato Module
│   ├── httpx/               # Decode/Respond/paginación
│   ├── errs/                # errores de dominio → HTTP
│   ├── middleware/          # authn, authz, ratelimit, timeout, logging
│   ├── database/            # GORM, pool, transacciones, migraciones
│   ├── logger/              # slog
│   └── validate/
├── internal/
│   ├── config/              # ✅ hecho
│   ├── container/           # wiring explícito de todo
│   └── modules/
│       ├── users/           # módulo de referencia
│       └── auth/
├── migrations/
├── docs/
└── Makefile · docker-compose.yml · Dockerfile
```

## Correspondencia con NestJS

| Nest | Aquí |
|---|---|
| `@Module` | paquete-feature con `Register(r chi.Router)` |
| Contenedor de DI | wiring explícito en `internal/container` |
| `@Controller` / `@Get` | handler + registro explícito de rutas |
| `@Injectable` | struct con interfaces como dependencias |
| Pipes | `httpx.Decode[T]` — parsea y valida en un paso |
| Guards | middleware: `RequireAuth`, `RequireRole` |
| Interceptors | middleware |
| Exception filters | mapeo central en `core/errs` |
| `nest g resource` | `webbase g module <nombre>` |
| Swagger automático | swaggo desde comentarios |

## Fases

Cada fase: un concepto que entender, código que escribir, algo que probar.

### Fase 1 — Kernel y ciclo de vida
- Sacar el cableado fuera de `main`; dejarlo en ~20 líneas.
- `core/server`: arranque y apagado ordenado con `signal.NotifyContext` +
  `srv.Shutdown(ctx)`.
- `core/logger`: `slog` con salida JSON en producción y legible en desarrollo.
- `core/module`: el contrato `Module` que implementará cada feature.
- Middleware de request ID que inyecta el logger en el `context`.

*Concepto: por qué un servidor debe morir despacio; `context` como propagación
de cancelación.*

### Fase 2 — Errores y capa HTTP
- `core/errs`: errores de dominio tipados (`NotFound`, `Conflict`, `Validation`,
  `Unauthorized`, `Forbidden`, `Internal`) con un único traductor a JSON+status.
- `core/httpx`: `Respond`, `Decode[T]` con genéricos (decodifica + valida),
  paginación y estructura de respuesta consistente.
- Nunca más un `w.WriteHeader` suelto en un handler.

*Concepto: `errors.Is`/`errors.As`, envoltura de errores, genéricos.*

### Fase 3 — Container (inyección de dependencias explícita)
- `internal/container`: un archivo que construye repos → services → handlers →
  módulos, en orden y a la vista.
- Interfaces declaradas en el paquete consumidor, no junto a la implementación.

*Concepto: inversión de dependencias sin framework de DI; por qué el compilador
es mejor que la reflexión.*

### Fase 4 — Persistencia
- `core/database`: apertura de GORM con el driver `postgres`, pool configurado
  vía `db.DB()` (`SetMaxOpenConns`, `SetConnMaxLifetime`), logger de GORM puenteado
  a `slog`, y comprobación de salud real.
- Modelo base propio: UUID como clave primaria, `CreatedAt`/`UpdatedAt`,
  borrado lógico opcional.
- Migraciones embebidas con `//go:embed`, ejecutables por CLI.
- Gestor de transacciones: el *service* coordina, no el repositorio.
- Traducción de errores de GORM y Postgres a `core/errs`.

*Concepto: el patrón repositorio, y por qué la transacción no vive dentro de él.*

### Fase 5 — Módulo de referencia: users
CRUD completo y honesto — dto, handler, service, repository, tests — con
paginación, filtros y ordenación. Es la plantilla canónica que copiará el
generador de la Fase 9.

### Fase 6 — Autenticación
- Registro y login, hash con bcrypt.
- Access token corto + refresh token con rotación.
- Middleware `RequireAuth` y `RequireRole`.
- Usuario en el `context` mediante claves tipadas.

*Concepto: firmar y verificar JWT a mano; por qué las claves de contexto se tipan.*

### Fase 7 — Transversales
Rate limiting, timeout por petición, límite de tamaño de body,
`/health` frente a `/ready`, cabeceras de seguridad.

### Fase 8 — Tests
- Tests de servicio en tabla, con dobles de los repositorios (sin base de datos).
- Tests de integración de handlers con `httptest` y Postgres real vía
  docker-compose.
- Un helper que levanta la aplicación completa para pruebas de extremo a extremo.

### Fase 9 — Experiencia de desarrollo: el CLI
- `webbase g module posts` genera los archivos del módulo desde plantillas
  `text/template` embebidas, y muestra la línea a añadir en el container.
- `webbase migrate up|down|create`.
- `make setup` renombra el módulo de Go al clonar.
- Makefile, air, Dockerfile multi-etapa, docker-compose.

*Esta fase es la que convierte "un repo bien hecho" en un framework.*

### Fase 10 — Documentación
Swagger con swaggo, README con quickstart, y una guía «tu primer módulo en
5 minutos».
