# WebBase

**Una base para escribir APIs en Go sin volver a empezar desde cero cada vez.**

Clonas, ejecutas dos comandos, y ya tienes servidor, configuración, base de
datos, migraciones, autenticación, validación, manejo de errores, tests y
documentación funcionando. A partir de ahí solo escribes lo que hace tu
aplicación diferente.

```bash
git clone <este-repo> miapp && cd miapp
make setup MODULE=github.com/tuusuario/miapp
make dev
```

```bash
webbase g module posts    # y ya tienes un CRUD completo con tests
```

---

## El problema que resuelve

Empezar una API en Go es rápido. Tienes un servidor en quince líneas.

Lo que no es rápido es todo lo demás: decidir cómo se estructuran los errores,
dónde vive la validación, cómo se apaga el proceso sin cortar peticiones, cómo
se organizan las migraciones, dónde se comprueban los permisos, cómo se prueba
sin levantar medio sistema. Son decisiones que **cada proyecto vuelve a tomar**,
casi siempre con prisa, y de las que depende cómo se vivirá ese código dentro de
un año.

Frameworks como NestJS resuelven eso con una estructura impuesta: sabes dónde va
cada cosa porque el framework lo decide por ti. En Go no existe un equivalente
claro, y los intentos suelen copiar el mecanismo de Nest —contenedores de
dependencias por reflexión, decoradores, registros mágicos— que en Go se sienten
como pelear contra el lenguaje.

**WebBase copia la ergonomía, no el mecanismo.** La estructura clara y el
generador de código sí; la magia en tiempo de ejecución, no.

## La idea: Nest sin la magia de Nest

| En NestJS | Aquí | La diferencia |
|---|---|---|
| `@Module` | Un paquete con `Name()` y `Mount(router)` | Un interface de dos métodos |
| Contenedor de DI | `internal/container/container.go` | Una función que llama a constructores en orden |
| `@Injectable` | Un struct con interfaces como dependencias | El compilador comprueba el grafo |
| `@Controller` / `@Get` | Un handler y un `Mount` explícito | Las rutas se leen, no se deducen |
| Pipes | `httpx.Decode[T]` | Genéricos: parsea y valida en un paso |
| Guards | `RequireAuth`, `RequireRole` | Middleware de toda la vida |
| Exception filters | `core/errs` | Un solo punto traduce errores a HTTP |
| `nest g resource` | `webbase g module` | Plantillas embebidas en el binario |

La diferencia de fondo está en el contenedor. Nest resuelve el grafo de
dependencias **en tiempo de ejecución**, leyendo decoradores por reflexión. Aquí
lo resuelve **el compilador**:

```go
userRepo := users.NewRepository(db)
userSvc  := users.NewService(userRepo, hasher)
users.NewModule(users.NewHandler(userSvc), jwt)
```

Pierdes poder añadir algo y olvidarte del cableado. Ganas que **una dependencia
que falta no compile**, en lugar de convertirse en un `cannot resolve
dependency` la próxima vez que despliegues. Y ganas que ese archivo sea el
índice legible de tu aplicación: todo lo que existe cuando el proceso corre está
escrito ahí, en veinte líneas que se leen de arriba abajo.

---

## Cómo funciona: el viaje de una petición

Esta es la mejor forma de entender la base. Seguimos un
`POST /api/v1/users` desde que entra hasta que sale.

```
    petición
       │
       ▼
┌──────────────────────────────────────────────────┐
│  CADENA DE MIDDLEWARE          core/router       │
│                                                  │
│  RealIP → RequestID → Logger → Recoverer         │
│  → SecurityHeaders → CORS → RateLimit            │
│  → MaxBodySize → Timeout                         │
└──────────────────────────────────────────────────┘
       │
       ▼
┌──────────────────────────────────────────────────┐
│  RUTA + GUARDS                 users/module.go   │
│  RequireAuth → RequireRole("admin")              │
└──────────────────────────────────────────────────┘
       │
       ▼
┌──────────────────────────────────────────────────┐
│  HANDLER                       users/handler.go  │
│  leer entrada → llamar service → escribir salida │
└──────────────────────────────────────────────────┘
       │
       ▼
┌──────────────────────────────────────────────────┐
│  SERVICE                       users/service.go  │
│  reglas de negocio. No sabe qué es HTTP ni SQL.  │
└──────────────────────────────────────────────────┘
       │
       ▼
┌──────────────────────────────────────────────────┐
│  REPOSITORY                 users/repository.go  │
│  SQL. Traduce errores de Postgres al dominio.    │
└──────────────────────────────────────────────────┘
       │
       ▼
   PostgreSQL
```

### 1. La cadena de middleware

Antes de que ningún código tuyo se ejecute, la petición pasa por nueve capas. El
orden **no es arbitrario**:

- `RequestID` va antes que el logger porque el logger etiqueta con ese ID.
- `Recoverer` va **dentro** del logger, para que un pánico acabe registrado en
  lugar de perderse.
- `RateLimit` va después de CORS, para que un preflight del navegador no se
  lleve un 429.
- `Timeout` va el último, para no gastar su plazo en el trabajo de los anteriores.

A partir del logger, cada petición lleva un `*slog.Logger` **dentro del
context**. Eso significa que un service tres capas más abajo puede escribir una
línea correlacionada con la petición que la originó, sin que nadie haya tenido
que arrastrar el logger como parámetro:

```go
logger.From(ctx).Warn("algo raro", slog.String("user_id", id.String()))
```

### 2. Los guards

Las rutas se declaran en `module.go`, y la protección se aplica **al bloque
entero**, no ruta por ruta:

```go
r.Route("/api/v1/users", func(r chi.Router) {
    r.Use(middleware.RequireAuth(m.verifier))   // ← todo lo de dentro exige sesión

    r.Group(func(r chi.Router) {
        r.Use(middleware.RequireRole("admin"))  // ← y esto, además, ser admin
        r.Post("/", m.handler.create)
        r.Get("/", m.handler.list)
    })

    r.Get("/{id}", m.handler.get)               // el dueño o un admin
})
```

La razón de proteger el bloque y no cada ruta: cuando añadas una ruta nueva,
quedará protegida **por omisión**. Con la comprobación repetida ruta por ruta, el
error es una línea que falta, y una línea que falta no se ve.

### 3. El handler

Un handler bien escrito es aburrido y hace siempre lo mismo:

```go
func (h *Handler) create(w http.ResponseWriter, r *http.Request) {
    req, err := httpx.Decode[CreateRequest](r)   // 1. leer
    if err != nil {
        httpx.Error(w, r, err)
        return
    }

    u, err := h.svc.Create(r.Context(), req)     // 2. llamar
    if err != nil {
        httpx.Error(w, r, err)
        return
    }

    httpx.Created(w, NewResponse(u))             // 3. escribir
}
```

Nada de `w.WriteHeader`, nada de `json.NewEncoder`, ningún `switch` sobre tipos
de error. Si un handler crece más allá de esto, lo que ha crecido pertenece al
service.

`Decode[T]` es el equivalente al ValidationPipe de Nest, y hace cinco cosas de
una vez: comprueba el `Content-Type`, limita el tamaño del cuerpo, rechaza
campos que el DTO no declara, **normaliza** (recorta espacios, pasa el correo a
minúsculas) y valida. Cada fallo sale ya con su código HTTP correcto.

### 4. El service

Aquí viven las reglas. Y este paquete **no sabe qué es HTTP ni qué es SQL**: no
ve un `ResponseWriter`, no ve GORM. Recibe y devuelve tipos del dominio.

Esa ignorancia es lo que permite probarlo entero sin base de datos, y
reutilizarlo desde un comando de CLI —que es exactamente lo que hace
`webbase create-admin`.

### 5. El repository

Traduce entre el dominio y SQL, y **traduce los errores de PostgreSQL a errores
de dominio**:

```go
if database.IsUniqueViolation(err) && database.ConstraintName(err) == "users_email_key" {
    return errs.Conflict("ese correo ya está registrado").WithCode("email_taken")
}
```

A partir de ahí, nadie más sabe que existe GORM. El service recibe un
`errs.Conflict` y el handler lo convierte en un 409 sin tocar nada específico de
la base de datos.

### 6. La vuelta: los errores

Todo error acaba en `httpx.Error`, que es el **único** punto de la aplicación
que traduce errores a HTTP. Y ahí hay una frontera de seguridad:

```go
type Error struct {
    Message string   // PÚBLICO  → viaja al cliente
    Fields  []Field  // PÚBLICO  → viaja al cliente
    cause   error    // PRIVADO  → solo al log
}
```

Cualquier error que **no** sea de dominio se convierte en un 500 genérico con el
original guardado como causa. El efecto práctico: filtrar información al cliente
exige declararlo a propósito, y el olvido nunca filtra. Un
`dial tcp 10.0.3.14:5432: connection refused` sale como *"error interno del
servidor"* y la IP se queda en el log.

---

## Dónde vive cada cosa

```
core/          EL FRAMEWORK. No conoce tu aplicación.
├── server/      arranque y apagado ordenado
├── router/      router base + cadena de middleware
├── module/      el contrato Module
├── httpx/       Decode, respuestas, paginación
├── errs/        errores de dominio → HTTP
├── validate/    validación por tags
├── middleware/  logger, recover, auth, rate limit, seguridad
├── database/    GORM, pool, transacciones, migraciones
├── identity/    quién hace la petición
├── token/       JWT y refresh tokens
├── password/    bcrypt
├── ratelimit/   cubo de fichas
└── logger/      slog

internal/      TU APLICACIÓN. Consume core.
├── config/      variables de entorno
├── container/   ← el índice: aquí se construye todo
├── modules/     ← TUS FEATURES
│   ├── health/    /health y /ready
│   ├── auth/      registro, login, refresh
│   ├── users/     el módulo de referencia
│   └── openapi/   Swagger UI
├── cli/         la herramienta webbase
├── apptest/     helper para tests de extremo a extremo
└── e2e/         recorridos completos

cmd/
├── api/         el servidor
└── webbase/     la herramienta

migrations/    SQL versionado, embebido en el binario
docs/          guías y la especificación OpenAPI generada
```

### Las reglas que sostienen todo

1. **`core/` nunca importa `internal/`.** La dependencia va en un solo sentido.
   Cuando `core` necesita configuración, define su propio struct y `main.go`
   traduce. Es lo que te permitirá extraer `core/` a su propio módulo el día que
   quieras reutilizarlo entre proyectos.

2. **Los services nunca ven `*gorm.DB`.** Hablan con interfaces declaradas en el
   paquete que las consume. Es lo que mantiene los tests sin base de datos.

3. **Wiring explícito.** Ningún `init()`, ningún registro global, ningún escaneo
   de paquetes. Si algo existe en tiempo de ejecución, es porque una línea
   legible lo construyó.

4. **Los comentarios explican el *porqué*.** El código ya dice el *qué*. Cuando
   una decisión tenía una alternativa razonable que se descartó, el comentario
   dice por qué.

---

## Los módulos

**Un módulo es una feature completa en un paquete.** Todo lo que hay que saber
sobre usuarios está en `internal/modules/users/`: sus rutas, su lógica, su SQL,
sus tests. No hay una tabla central de rutas que mantener en paralelo, ni un
archivo de configuración que tocar en tres sitios.

El contrato es diminuto a propósito:

```go
type Module interface {
    Name() string          // para el log de arranque
    Mount(r chi.Router)    // registra sus propias rutas
}
```

### Anatomía

```
internal/modules/posts/
├── model.go        la entidad, tal como vive en la base de datos
├── dto.go          lo que entra y lo que sale por el cable
├── repository.go   SQL: consultas, filtros, orden
├── service.go      la lógica de negocio
├── handler.go      HTTP: leer, llamar, escribir
├── module.go       las rutas
└── service_test.go tests sin base de datos
```

**Modelo y DTO están separados a propósito, y la razón es de seguridad.** El
modelo `User` no tiene tags `json`, y el DTO `Response` **no tiene campo de
contraseña**. Con un solo struct habría que confiar en un `json:"-"` que
cualquiera puede borrar en un refactor sin que falle ningún test; con tipos
separados, exponer el hash exigiría añadir el campo a mano.

### Crear uno

```bash
webbase g module posts
```

Nueve archivos en un segundo: los seis del módulo, su test, y el par de
migraciones con la numeración continuando la que ya existe.

Todos los nombres —paquete, tipo, variable, tabla, ruta— salen de **esa sola
palabra**. Da igual cómo la escribas: `post`, `posts`, `Post` y `BlogPost`
producen resultados coherentes.

```
posts    →  paquete posts
            tipo Post
            variable post
            tabla posts
            ruta /api/v1/posts
```

¿Quieres ver qué haría antes de que escriba nada? `--dry-run`.

### Cablearlo

Esto el generador **no lo hace**, y es deliberado: `container.go` es el índice
legible de tu aplicación, y una herramienta que lo edita sola acaba
desordenándolo. Son tres líneas, y el comando te las imprime:

```go
import "github.com/tuusuario/miapp/internal/modules/posts"

postRepo := posts.NewRepository(db)                       // repositorios
postSvc  := posts.NewService(postRepo)                    // servicios
posts.NewModule(posts.NewHandler(postSvc), jwt),          // módulos
```

Si te dejas una, **no compila**. Esa es la ventaja de no tener un contenedor por
reflexión: el error sale ahora, no al arrancar en producción.

### Ajustarlo

Tres archivos describen la misma entidad y tienen que coincidir. Busca los
`TODO`:

| Archivo | Qué pones |
|---|---|
| `migrations/…_create_posts_table.up.sql` | Las columnas, los índices, las restricciones |
| `model.go` | Los campos del struct |
| `dto.go` | Qué se acepta al crear, qué se puede modificar, qué se devuelve |

Y ya está funcionando:

```bash
make test && make run
```

El paso a paso completo, con los casos que vas a necesitar después
—que solo el autor pueda editar, que algunas rutas sean públicas, que un slug
repetido dé un 409 claro— está en **[docs/PRIMER-MODULO.md](docs/PRIMER-MODULO.md)**.

---

## Empezar

### 1. Clonar y preparar

```bash
git clone <este-repo> miapp && cd miapp
make setup MODULE=github.com/tuusuario/miapp
```

`make setup` renombra el módulo de Go en `go.mod` y en todos los imports, crea
el `.env` a partir de `.env.example` y le genera un `JWT_SECRET`.

### 2. La base de datos

```bash
make db-up          # PostgreSQL en Docker
```

O con uno que ya tengas: ajusta `DB_*` en el `.env` y crea las bases.

```sql
CREATE ROLE webbase LOGIN PASSWORD 'tu-contraseña' CREATEDB;
CREATE DATABASE webbase      OWNER webbase;
CREATE DATABASE webbase_test OWNER webbase;
```

> ⚠️ `docker-compose.yml` escucha en el 5432. Si ya tienes PostgreSQL instalado
> en la máquina, usa uno u otro: los dos a la vez chocan.

### 3. Arrancar

```bash
make dev     # con recarga en caliente
```

Las migraciones se aplican solas.

- API — <http://localhost:8080>
- Documentación — <http://localhost:8080/swagger>
- Estado — `/health` y `/ready`

### 4. Tu primer administrador

El registro público **siempre** crea usuarios con rol `user`, y crear
administradores exige ya serlo. Es el huevo y la gallina, y no es un descuido:
es la consecuencia deseada de cerrar bien la API. El círculo se rompe desde la
línea de comandos, que exige acceso al servidor y no solo a la URL pública:

```bash
make create-admin EMAIL=tu@correo.com PASSWORD=una-contraseña-larga
```

---

## Qué trae resuelto

| | |
|---|---|
| **Servidor** | chi, apagado ordenado, plazos por petición, límite de cuerpo |
| **Configuración** | Variables de entorno con `.env` opcional y valores por defecto |
| **Errores** | Tipados por dominio, traducidos a HTTP en un solo punto |
| **Validación** | Por tags de struct, con normalización antes de validar |
| **Base de datos** | GORM sobre pgx, pool configurado, transacciones por context |
| **Migraciones** | SQL versionado, embebido en el binario |
| **Autenticación** | JWT + refresh tokens con rotación y detección de robo |
| **Autorización** | Middleware por rol y reglas de propiedad en el service |
| **Protección** | Rate limiting, cabeceras de seguridad, CORS |
| **Observabilidad** | Logs estructurados con `slog`, request ID, `/health` y `/ready` |
| **Tests** | 4 niveles, con PostgreSQL real y aislamiento por paquete |
| **Documentación** | OpenAPI generado del código, Swagger UI en `/swagger` |
| **Herramientas** | Generador de módulos, migraciones, `create-admin` |

Algunas decisiones que quizá te ahorren un dolor de cabeza más adelante:

- **UUID v7 como clave primaria.** Un v4 aleatorio dispersa las inserciones por
  todo el índice B-tree y lo fragmenta; el v7 lleva el tiempo en los bits altos e
  inserta al final, como un autoincremental. De propina, ordenar por ID ordena
  por antigüedad.
- **422 para validación, no 400.** El 400 significa "no te he entendido"; el 422,
  "te he entendido y no cumples las reglas". El frontend usa esa diferencia para
  saber si puede pintar errores campo por campo.
- **El login tarda lo mismo exista la cuenta o no.** Si el correo no existe se
  cifra igualmente: sin ese trabajo en balde, la respuesta llegaría en
  microsegundos frente a los ~60 ms de bcrypt, y el reloj delataría qué cuentas
  existen aunque el mensaje fuera idéntico.
- **Lista blanca de ordenación.** `ORDER BY` no admite parámetros, así que el
  nombre de la columna se concatena literal en el SQL. Del cliente solo llega
  una *clave*; el SQL sale de un mapa que escribiste tú.
- **`/health` no comprueba la base de datos.** Si lo hiciera, un corte de red de
  treinta segundos haría que el orquestador reiniciara todas las réplicas a la
  vez. Para eso está `/ready`: un fallo ahí te saca del balanceador sin
  reiniciarte.

---

## El plan y lo que salió

La base se construyó en diez fases, cada una cerrada y verificada antes de pasar
a la siguiente. Está todo documentado en [CLAUDE.md](CLAUDE.md): qué se
construyó, qué se decidió y por qué.

| Fase | Qué añadió | Desvíos del plan |
|---|---|---|
| 1 | Kernel y ciclo de vida | Se añadió `core/router`: la cadena de middleware *es* una opinión del framework |
| 2 | Errores y capa HTTP | — |
| 3 | Container | — |
| 4 | Persistencia | — |
| 5 | Módulo de referencia: users | `core/password` se adelantó desde la fase 6: la tabla lo exigía |
| 6 | Autenticación | — |
| 7 | Transversales | — |
| 8 | Tests | Makefile y docker-compose se adelantaron: sin ellos los tests no son reproducibles |
| 9 | El CLI | — |
| 10 | Documentación | — |

Lo más valioso del recorrido no fue el código previsto, sino **los seis defectos
reales que los tests destaparon**:

1. `logger.From` nunca devolvía `nil`, así que el logger de GORM era código
   muerto: las migraciones se registraban por el logger global (fase 4).
2. `Decode` validaba **antes** de normalizar, así que un correo pegado con
   espacios —lo que hace cualquiera al copiar— se rechazaba con un 422
   incomprensible (fase 5).
3. La revocación masiva por robo de token se ejecutaba **dentro** de la
   transacción, y el rollback posterior **deshacía la propia medida de
   seguridad** (fase 6).
4. `Limiter.Retry` consumía la ficha por la que estaba preguntando (fase 7).
5. Los paquetes de test compartían base de datos y se pisaban entre sí en
   paralelo, con fallos intermitentes y desconcertantes (fase 8).
6. `Plural("posts")` daba `"postses"` y `Snake("POST")` daba `"p_o_s_t"`
   (fase 9).

Ninguno se habría encontrado leyendo el código.

---

## Comandos

```bash
make                       # lista todos los objetivos
make dev                   # recarga en caliente
make test                  # todos los tests
make test-integration      # exige PostgreSQL: falla si no lo encuentra
make test-race             # con detector de condiciones de carrera
make cover                 # cobertura (cover-html para el informe navegable)
make lint                  # vet + comprobación de formato
make docs                  # regenera la especificación OpenAPI
make generate NAME=posts   # genera un módulo
make migrate               # aplica las migraciones pendientes
make db-up                 # PostgreSQL en Docker
```

La herramienta directamente:

```bash
webbase g module posts [--dry-run] [--force]
webbase migrate up | down [n] | status | create <nombre> | force <version>
webbase create-admin --email <correo> --password <contraseña>
```

## Configuración

Todo por variables de entorno. `.env.example` documenta cada una **con su
porqué**; cópialo a `.env` y ajusta.

Las que importan de verdad en producción:

| Variable | Por qué |
|---|---|
| `JWT_SECRET` | **Obligatoria.** Mínimo 32 caracteres; sin ella el arranque falla |
| `APP_ENV=production` | Logs en JSON y sin atajos de desarrollo |
| `DB_SSLMODE` | `require` o `verify-full` fuera de local |
| `HTTP_CORS_ORIGINS` | Tus dominios reales, sin `*` |
| `HTTP_TRUST_PROXY` | `true` **solo** si hay un reverse proxy delante |
| `HTTP_HSTS` | `true` **solo** con HTTPS y certificado válido |
| `HTTP_DOCS` | `false` para no publicar el mapa de endpoints |
| `DB_AUTO_MIGRATE` | `false` con varias réplicas; migra en un paso aparte |

## Tests

Cuatro niveles, cada uno probando lo que el de abajo **no puede**:

| Nivel | Con qué | Qué prueba |
|---|---|---|
| `service_test.go` | Dobles en memoria | Decisiones de negocio |
| `repository_test.go` | PostgreSQL real | Lo que solo PostgreSQL sabe |
| `handler_test.go` | Un módulo por HTTP | Rutas, status, serialización |
| `internal/e2e` | La aplicación entera | El cableado y lo transversal |

```bash
make test               # los de integración se saltan si no hay PostgreSQL
make test-integration   # los exige: falla en vez de saltarlos
```

Esa distinción importa: en tu máquina `go test ./...` debe funcionar sin montar
nada, pero en CI saltarlos en silencio significaría pasar en verde sin haber
ejecutado ni uno de los tests que de verdad prueban el SQL.

Cada paquete de test usa **su propia base de datos**, creada al vuelo: los
paquetes corren en paralelo y compartirla los haría interferir.

## Producción

```bash
make docker-build
docker run --env-file .env -p 8080:8080 webbase:latest
```

Imagen multi-etapa: se compila con el toolchain completo y se ejecuta sobre
alpine con un usuario sin privilegios. Las migraciones van embebidas en el
binario, así que el fallo clásico de desplegar sin ellas no puede ocurrir.

Antes de desplegar:

- [ ] `JWT_SECRET` propio y fuera del repositorio
- [ ] `APP_ENV=production`
- [ ] `DB_SSLMODE=require` o `verify-full`
- [ ] `HTTP_CORS_ORIGINS` con los dominios reales
- [ ] `HTTP_TRUST_PROXY` acorde a si hay proxy o no
- [ ] Decidir sobre `HTTP_DOCS`
- [ ] Con varias réplicas: `DB_AUTO_MIGRATE=false` y migrar aparte

### Lo que aún no resuelve

Está declarado, no escondido:

- **El rate limiting guarda su estado en memoria.** Con tres réplicas y un
  límite de 120/min, pasan 360/min. `middleware.Limiter` es un interface
  precisamente para que cambiarlo por Redis sea una línea del container.
- **Los refresh tokens caducados no se limpian solos.** `DeleteExpired` existe
  pero necesita una tarea periódica que lo llame.
- **No hay verificación de correo ni recuperación de contraseña.**
- **La especificación OpenAPI se regenera a mano** con `make docs`.

---

## Desarrollar con IA

Esta base está preparada para que un asistente de IA —Claude, Copilot, Cursor,
el que uses— pueda trabajar en ella **sin que tengas que explicarle el proyecto
cada vez**.

### Por qué funciona bien con IA

No es magia ni configuración especial: son las mismas propiedades que hacen el
código legible para una persona.

| Propiedad | Por qué importa para una IA |
|---|---|
| **Estructura repetida** | Los cuatro módulos son iguales. Ver uno es entender todos. |
| **Wiring explícito** | El grafo de dependencias se lee en un archivo, no se deduce por reflexión. |
| **Fronteras claras** | «Esto va en el service» tiene una respuesta objetiva, no una opinión. |
| **Errores tipados** | No hay que adivinar qué status devuelve cada caso. |
| **Comentarios que dicen el porqué** | La IA no propone «mejoras» que ya se descartaron por una razón. |
| **Tests como red** | `make test` verifica de verdad si un cambio rompió algo. |

Lo que más ayuda es lo último de la tabla. Cuando un comentario dice *«el mapa
de ordenación no es comodidad, es seguridad: `ORDER BY` no admite parámetros»*,
ninguna IA va a proponer «simplificarlo» concatenando la columna.

### Los archivos que lee la IA

```
CLAUDE.md    ← manual operativo. Claude Code lo carga solo en cada sesión.
AGENTS.md    ← lo mismo, para las herramientas que buscan ese nombre.
```

**[CLAUDE.md](CLAUDE.md)** no es documentación general: es un manual de
instrucciones. Contiene las cuatro reglas que no se rompen, las convenciones,
una lista de *qué no hacer nunca*, recetas paso a paso para las tareas
habituales (crear un módulo, añadir un campo, proteger una ruta, usar una
transacción) y una tabla de **trampas conocidas** — cosas que ya fallaron en
este código, para que no vuelvan a fallar.

La historia está aparte, en [docs/BITACORA.md](docs/BITACORA.md), justamente
para que no ocupe el contexto de cada sesión.

### Cómo pedir las cosas

Lo que hace que salga bien:

```
✅ «Añade a users un endpoint para cambiar la contraseña.
    Sigue el patrón de UpdateFor para los permisos y añade el test.»

✅ «Genera un módulo de artículos con título, cuerpo y slug único.
    El slug repetido debe dar 409, como el correo en users.»

✅ «Revisa que ningún handler tenga lógica de negocio.»
```

- **Di el módulo y la capa.** «Añade a `users` un endpoint que…» es mucho mejor
  que «añade un endpoint».
- **Apunta a `users` como referencia.** Es el módulo canónico y está comentado
  decisión por decisión.
- **Pide el test.** El proyecto tiene 307; un cambio sin test desentona.
- **Pide `make lint && make test` al final.** Ese es el criterio de terminado.

### Qué revisar de lo que te entregue

Cuatro comprobaciones rápidas que cazan casi todo:

- [ ] ¿Hay `w.WriteHeader` o `errors.New` en algún handler? → debería ser `httpx.*` y `errs.*`
- [ ] ¿El modelo nuevo lleva tags `json`? → los datos públicos van en un DTO `Response`
- [ ] ¿Hay reglas de negocio en el handler? → van en el service
- [ ] ¿El container sigue leyéndose de arriba abajo? → no debe reordenarse

Y la definitiva: `make lint && make test`.

### Si usas otra herramienta

`AGENTS.md` y `CLAUDE.md` son texto plano. Si tu herramienta busca otro nombre
—`.cursorrules`, `.github/copilot-instructions.md`— basta con apuntarlo al mismo
contenido:

```bash
ln -s ../../CLAUDE.md .github/copilot-instructions.md
```

---

## Documentación

| Documento | Para qué |
|---|---|
| **[docs/PRIMER-MODULO.md](docs/PRIMER-MODULO.md)** | Tu primer módulo, paso a paso |
| **[CLAUDE.md](CLAUDE.md)** | Manual operativo: reglas, recetas y trampas conocidas |
| **[AGENTS.md](AGENTS.md)** | Lo mismo, para otras herramientas de IA |
| **[docs/BITACORA.md](docs/BITACORA.md)** | Cómo se construyó y por qué se decidió cada cosa |
| **[docs/ROADMAP.md](docs/ROADMAP.md)** | El plan original |
| `/swagger` | La API, generada del propio código |

## Licencia

MIT.
