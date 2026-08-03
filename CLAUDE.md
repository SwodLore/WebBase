# CLAUDE.md — instrucciones para trabajar en este proyecto

Este archivo lo lee tu asistente de IA al empezar cada sesión. Es un **manual
operativo**, no documentación: dice dónde va cada cosa, qué patrones seguir y
qué no romper.

- ¿Buscas *qué es* el proyecto? → [README.md](README.md)
- ¿Buscas *por qué* se decidió algo? → [docs/BITACORA.md](docs/BITACORA.md)
- ¿Vas a escribir un módulo? → [docs/PRIMER-MODULO.md](docs/PRIMER-MODULO.md)

---

## Qué es esto

API en Go con estructura impuesta, inspirada en la ergonomía de NestJS pero sin
sus mecanismos: **nada de inyección de dependencias por reflexión, nada de magia
en tiempo de ejecución**. Si falta una dependencia, no compila.

```
core/        el framework. NO conoce la aplicación.
internal/    la aplicación. Consume core.
cmd/         api (servidor) y webbase (herramienta).
migrations/  SQL versionado, embebido en el binario.
```

## Comandos

```bash
make dev                   # desarrollo con recarga en caliente
make test                  # tests (los de integración se saltan sin Postgres)
make test-integration      # los exige: falla si no encuentra Postgres
make test-race             # con detector de condiciones de carrera
make lint                  # go vet + comprobación de formato
make generate NAME=posts   # genera un módulo completo
make migrate               # aplica las migraciones pendientes
make docs                  # regenera la especificación OpenAPI
make create-admin EMAIL=… PASSWORD=…
```

**Antes de dar por terminado cualquier cambio:** `make lint && make test`.

## Base de datos local

PostgreSQL 18.4 (Homebrew) en `localhost:5432`, ya configurado:

| | |
|---|---|
| Rol de la aplicación | `webbase` / `root1234` (no superusuario, con `CREATEDB`) |
| Base de desarrollo | `webbase` |
| Base de tests | `webbase_test` (cada paquete crea la suya: `webbase_test_users`…) |
| Superusuario | `alessandro` — **no existe el rol `postgres`** |

⚠️ `pg_hba.conf` está en **`trust`**: la contraseña no se verifica en local.
`DB_PASSWORD` hoy es decorativo.

⚠️ `docker-compose.yml` usa el puerto 5432 y **choca con el PostgreSQL nativo**.
Usa uno u otro.

---

## Las cuatro reglas que no se rompen

Si un cambio incumple alguna, está mal aunque compile.

### 1. `core/` nunca importa `internal/`

La dependencia va en un solo sentido. Cuando `core` necesita configuración,
define **su propio struct** y `main.go` traduce:

```go
// core/server/server.go
type Config struct { Addr string; ReadTimeout time.Duration /* … */ }

// cmd/api/main.go
server.New(server.Config{Addr: cfg.HTTP.Addr(), /* … */ }, handler, log)
```

Es lo que permitirá extraer `core/` a su propio módulo algún día.

### 2. Los services nunca ven `*gorm.DB`

Hablan con interfaces declaradas **en el paquete que las consume**, no junto a
la implementación:

```go
// users/service.go — el consumidor declara lo que necesita
type Store interface {
    Create(ctx context.Context, u *User) error
    ByID(ctx context.Context, id uuid.UUID) (*User, error)
}

// users/repository.go — la implementación confirma que cumple
var _ Store = (*Repository)(nil)
```

Se llama `Store` y no `Repository` por lo mismo que existe `io.Reader` y no
`FileInterface`: el nombre describe el **papel**, no quién lo cumple.

### 3. Wiring explícito

Ningún `init()`, ningún registro global, ningún escaneo de paquetes. Si algo
existe en tiempo de ejecución, es porque una línea legible de
`internal/container/container.go` lo construyó.

**Nunca edites el container automáticamente ni lo reordenes.** Es el índice
legible de la aplicación; sus secciones (infraestructura → repositorios →
servicios → módulos) están ordenadas por dependencia. Si necesitas subir una
línea, es señal de que una dependencia va al revés.

### 4. Un solo `os.Exit`, en `main()`

Nada de `log.Fatal` disperso: no ejecuta los `defer`, y hay `defer` que cierran
el pool de la base de datos.

---

## Convenciones

| | |
|---|---|
| **Idioma** | Código, identificadores y paquetes en **inglés**. Comentarios, documentación, mensajes de log y de error en **español**. |
| **Comentarios** | Explican el **porqué**, no el qué. Si una decisión tenía una alternativa razonable que se descartó, di por qué. |
| **Tests** | Nombres en español y descriptivos: `TestElCorreoEsInsensibleAMayusculas`. |
| **Errores** | Siempre `core/errs`. Nunca `errors.New` devuelto a un handler. |
| **Respuestas** | Siempre `core/httpx`. Nunca `w.WriteHeader` ni `json.NewEncoder` en un handler. |
| **Formato** | `gofmt`. `make lint` lo comprueba. |

### Qué NO hacer nunca

- ❌ Añadir tags `json` a un modelo de dominio → usa un DTO `Response`.
- ❌ `w.WriteHeader(...)` o `json.NewEncoder(w)` en un handler → `httpx.*`.
- ❌ Concatenar valores del cliente en SQL, sobre todo en `ORDER BY` → lista blanca.
- ❌ Comprobar unicidad con un `SELECT` previo → índice único + traducir el 23505.
- ❌ `AutoMigrate` de GORM → migración SQL versionada.
- ❌ Devolver el error interno al cliente → `errs.Internal(err)` lo guarda como causa.
- ❌ Poner reglas de negocio en un handler o en un repository → van en el service.
- ❌ Un `Update` de GORM sin `Select(...)` → escribiría todas las columnas.
- ❌ Añadir una librería sin necesidad real. La base tiene pocas dependencias a propósito.

---

## Anatomía de un módulo

Todo lo que hay que saber sobre una feature vive en su paquete.

```
internal/modules/users/
├── model.go        entidad de base de datos. SIN tags json.
├── dto.go          Create/UpdateRequest, Response, Normalize()
├── repository.go   SQL, filtros, orden, traducción de errores
├── service.go      lógica de negocio + los interfaces que consume
├── handler.go      HTTP: leer → llamar → escribir
└── module.go       rutas y guards
```

**`internal/modules/users` es el módulo de referencia.** Ante cualquier duda de
estilo o de patrón, míralo: tiene propiedad, roles, conflictos, normalización y
paginación, todo comentado. El generador copia su estructura.

### Responsabilidad de cada capa

| Capa | Sí | No |
|---|---|---|
| `handler` | Leer entrada, llamar al service, escribir salida | Decidir nada |
| `service` | Reglas de negocio, permisos por datos | Saber qué es HTTP o SQL |
| `repository` | SQL, traducir errores de Postgres | Decidir nada |
| `module` | Rutas y middleware | Lógica |

---

## Recetas

### Crear un módulo

```bash
make generate NAME=posts
```

Genera 9 archivos. Luego, **a mano** en `internal/container/container.go`:

```go
postRepo := posts.NewRepository(db)              // sección Repositorios
postSvc  := posts.NewService(postRepo)           // sección Servicios
posts.NewModule(posts.NewHandler(postSvc), jwt), // sección Módulos
```

Después ajusta los `TODO` en `model.go`, `dto.go` y la migración — los tres
describen la misma entidad y deben coincidir.

### Añadir un endpoint a un módulo existente

1. DTO en `dto.go` si recibe cuerpo (con `Normalize()` si hay texto).
2. Método en `service.go` con la lógica.
3. Método en `handler.go`: leer → llamar → escribir.
4. Ruta en `module.go`, dentro del bloque de permisos que corresponda.
5. Test en `service_test.go`.

### Añadir un campo a una entidad

Los tres a la vez, o el esquema y el código se desincronizan:

```bash
webbase migrate create add_slug_to_posts   # 1. la migración
```
```go
// 2. model.go   → el campo en el struct
// 3. dto.go     → en CreateRequest/UpdateRequest/Response según toque
```

Y si el campo es actualizable, añádelo al `Select(...)` de `Update` en el
repository.

### Proteger una ruta

```go
r.Use(middleware.RequireAuth(m.verifier))          // exige sesión
r.Use(middleware.RequireRole("admin"))             // exige rol
```

Va **al principio del bloque**, no ruta por ruta: así una ruta nueva queda
protegida por omisión en lugar de quedar abierta por olvido.

**Si el permiso depende de los datos** —"solo el dueño"— no es un middleware:
va en el service, que es quien puede comparar con el recurso. Mira
`users.canAccess` y `users.UpdateFor`.

### Usar una transacción

Solo si una operación hace **varias escrituras** que deban confirmarse o
revertirse juntas. El service declara el interface y el container inyecta el
`*database.DB`:

```go
type TxManager interface {
    Tx(ctx context.Context, fn func(ctx context.Context) error) error
}

err := s.tx.Tx(ctx, func(ctx context.Context) error {
    // Los repositorios se unen solos: db.Session(ctx) encuentra la transacción.
    return s.store.Create(ctx, algo)
})
```

⚠️ **No la uses para "comprobar que no existe y luego insertar".** Eso es una
carrera que ninguna transacción impide en el aislamiento por defecto; lo impide
un índice único.

⚠️ Si dentro de la transacción vas a devolver un error, **cualquier escritura
que hagas ahí se revertirá**. Si necesitas que algo persista pese al error
—como la revocación de sesiones al detectar un token robado— hazlo fuera. Es un
fallo que ya ocurrió una vez; está en la bitácora, fase 6.

### Escribir tests

Cuatro niveles. Elige el más bajo que pueda probar lo que quieres:

| Nivel | Cuándo | Herramienta |
|---|---|---|
| `service_test.go` | Decisiones de negocio | Dobles en memoria |
| `repository_test.go` | Lo que solo Postgres sabe | `dbtest.New(t)` |
| `handler_test.go` | Rutas, status, serialización | `chi` + `dbtest` |
| `internal/e2e` | El cableado y lo transversal | `apptest.New(t)` |

`e2e` es el más lento y frágil: **pocos tests y gordos**, recorridos completos.
Los casos límite se prueban mejor abajo.

Un doble debe cumplir el contrato que se está probando. Si pruebas que la
contraseña no se filtra, el doble del hasher **no puede** devolver
`"hash("+plain+")"` — daría por bueno un código que sí la filtra.

### Regenerar la documentación

Tras tocar anotaciones `@Summary`, `@Param`… en un handler:

```bash
make docs
```

`docs/openapi/docs.go` es generado **y se commitea**: sin él el proyecto no
compila recién clonado.

---

## Trampas conocidas de este código

Cosas que ya han fallado aquí y conviene no repetir.

| Trampa | Qué pasa |
|---|---|
| `logger.From(ctx)` nunca devuelve `nil` | Para saber si *había* logger usa `logger.FromContext(ctx)`, que devuelve un booleano |
| `httpx.Decode` valida **después** de `Normalize()` | Si un DTO tiene texto que el usuario pega, dale `Normalize()` o los espacios darán 422 |
| GORM no considera error afectar a 0 filas | Comprueba `RowsAffected == 0` → `errs.NotFound` |
| `Update` sin `Select(...)` | Escribe todas las columnas; un campo vacío borra el dato |
| `r.Route("/x", …)` se queda con `/x` entero | Un `r.Get("/x", …)` declarado al lado nunca se ejecuta |
| Las bases de test no se borran solas | `make db-reset` si te estorban |

---

## Estado actual

| | |
|---|---|
| Fases completadas | 10 de 10 |
| Tests | 307, en verde también con `-race` |
| Cobertura | ~70 % |
| Módulos | `health`, `auth`, `users`, `openapi` |
| Migraciones | 2 |

**Deuda conocida** (detalle y motivo en [docs/BITACORA.md](docs/BITACORA.md)):

1. Rate limiting **en memoria** — no sirve con varias réplicas.
2. Refresh tokens caducados sin limpiar — `DeleteExpired` existe, nadie lo llama.
3. Sin verificación de correo ni recuperación de contraseña.
4. Las bases de test no se borran al terminar (deliberado).
5. El Dockerfile está revisado pero no construido.
6. La pluralización del generador falla con irregulares poco frecuentes.
7. `docs/openapi` se regenera a mano.

---

## Cómo pedir cambios a la IA en este proyecto

Lo que hace que salga bien:

- **Di el módulo y la capa.** «Añade a `users` un endpoint que…» es mucho mejor
  que «añade un endpoint».
- **Apunta a `users` como referencia** cuando quieras un patrón concreto.
- **Pide el test.** Este proyecto tiene 307; un cambio sin test desentona.
- **Pide `make lint && make test`** al final. Es el criterio de terminado.

Lo que conviene vigilar:

- Que no aparezcan `w.WriteHeader` ni `errors.New` en handlers.
- Que un modelo nuevo no lleve tags `json`.
- Que las reglas de negocio no se cuelen en el handler.
- Que el container siga leyéndose de arriba abajo.
