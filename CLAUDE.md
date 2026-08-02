# WebBase

Base opinada para APIs en Go, construida por fases. El objetivo: clonar,
ejecutar dos comandos y tener servidor, configuración, base de datos,
migraciones, autenticación, validación, manejo de errores, tests y
documentación ya resueltos.

Inspirada en la ergonomía de NestJS, sin importar sus mecanismos: **nada de
inyección de dependencias por reflexión, nada de magia en runtime**.

El plan completo está en [docs/ROADMAP.md](docs/ROADMAP.md).

## Comandos

```bash
go build ./...          # compilar
go vet ./...            # análisis estático
go test ./...           # tests (los de integración se saltan sin Postgres)
go test -race ./...     # con detector de condiciones de carrera
air                     # desarrollo con recarga en caliente
go run ./cmd/api        # ejecutar sin recarga
```

## Base de datos local

PostgreSQL 18.4 (Homebrew) en `localhost:5432`, ya configurado:

| | |
|---|---|
| Rol de la aplicación | `webbase` / `root1234` (no superusuario, con `CREATEDB`) |
| Base de desarrollo | `webbase` |
| Base de tests | `webbase_test` |
| Superusuario del servidor | `alessandro` (no existe el rol `postgres`) |

⚠️ `pg_hba.conf` está en **`trust`**: la contraseña no se verifica en conexiones
locales, cualquiera vale. Está bien para desarrollo, pero significa que
`DB_PASSWORD` hoy es decorativo. Para exigirla habría que cambiar `trust` por
`scram-sha-256` y recargar el servidor.

Las variables `TEST_DB_*` permiten apuntar los tests a otro Postgres sin tocar
código.

## Arquitectura

```
core/        el framework. No conoce la aplicación.
internal/    la aplicación. Consume core.
cmd/         puntos de entrada.
```

### Reglas que no se rompen

1. **`core/` nunca importa `internal/`.** La dependencia va en un solo sentido.
   Cuando `core` necesita configuración, define su propio struct (ver
   `server.Config`) y `main.go` traduce. Esto es lo que permitirá extraer
   `core/` a su propio módulo el día que quieras.

2. **Los services nunca ven `*gorm.DB`.** Hablan con interfaces de repositorio
   declaradas en el paquete que las consume, no junto a la implementación. Es
   lo que mantiene los tests sin base de datos.

3. **Wiring explícito.** Ningún `init()`, ningún registro global, ningún
   escaneo de paquetes. Si algo existe en runtime es porque alguien lo
   construyó en una línea que se puede leer.

4. **Un solo `os.Exit`,** en `main()`. Nada de `log.Fatal` disperso: no ejecuta
   los `defer`.

5. **Los comentarios explican el *porqué*, no el *qué*.** El código ya dice lo
   que hace. Este proyecto es también material de aprendizaje: si una decisión
   tiene una alternativa razonable que se descartó, el comentario dice por qué.

6. **Idioma:** código, identificadores y nombres de paquete en inglés;
   comentarios, documentación y mensajes de log en español.

### Correspondencia con NestJS

| Nest | Aquí |
|---|---|
| `@Module` | `core/module.Module` — `Name()` + `Mount(chi.Router)` |
| Contenedor de DI | `internal/container` (fase 3) |
| `@Controller` / `@Get` | handler + `Mount` explícito |
| Pipes | `httpx.Decode[T]` (fase 2) |
| Guards | middleware `RequireAuth` / `RequireRole` (fase 6) |
| Exception filters | `core/errs` (fase 2) |
| `nest g resource` | `webbase g module <nombre>` (fase 9) |

## Bitácora de fases

> Se actualiza en cada iteración. Cada entrada dice qué se construyó, qué
> decisiones se tomaron y qué quedó pendiente a propósito.

### ✅ Fase 1 — Kernel y ciclo de vida

**Construido**

| Archivo | Qué hace |
|---|---|
| `core/logger/logger.go` | `slog` (JSON en producción, texto en desarrollo) + transporte por `context` |
| `core/module/module.go` | El contrato `Module`: `Name()` + `Mount(chi.Router)` |
| `core/middleware/logger.go` | Inyecta el logger con request ID en el context; registra una línea por petición |
| `core/router/router.go` | Router base con la cadena de middleware + `Mount` de módulos |
| `core/server/server.go` | Arranque y apagado ordenado |
| `internal/modules/health/module.go` | Primer módulo, referencia mínima del contrato |
| `cmd/api/main.go` | Reducido a `run() error`; construye y arranca |

**Decisiones**

- **`core/router` no estaba en el roadmap original.** Se añadió porque la
  cadena de middleware base *es* una opinión del framework, y dejarla en
  `main.go` la habría hecho imposible de reutilizar.
- **Orden de la cadena** (de fuera hacia dentro): `RealIP` → `RequestID` →
  `RequestLogger` → `Recoverer` → `CORS`. El `Recoverer` va *por dentro* del
  logger para que los 500 por pánico queden registrados.
- **`RealIP` es condicional** (`HTTP_TRUST_PROXY`). Confiar en
  `X-Forwarded-For` sin un proxy delante permite falsear la IP del cliente, lo
  que rompería el rate limiting por IP de la fase 7.
- **Clave de context como `struct{}` privado**, no como string: una clave con
  tipo no exportado es inalcanzable desde otros paquetes y no puede colisionar.
- **La severidad del log se gradúa por status** (5xx→ERROR, 4xx→WARN,
  resto→INFO), para que filtrar por `error` muestre problemas reales.
- **`Shutdown` usa `context.Background()`**, no el ctx cancelado que disparó el
  apagado — usarlo abortaría el apagado en el instante en que empieza.

**Configuración nueva:** `LOG_LEVEL`, `HTTP_IDLE_TIMEOUT`,
`HTTP_SHUTDOWN_TIMEOUT`, `HTTP_TRUST_PROXY`, y `Config.IsProduction()`.

**Pendiente a propósito**

- El `Recoverer` de chi escribe a stdout al margen de `slog` y devuelve un 500
  con cuerpo vacío → se sustituye en la fase 2.
- `health` escribe el JSON a mano → pasa a `httpx.OK` en la fase 2.
- `/health` solo dice que el proceso responde, no que pueda trabajar. La
  distinción con `/ready` llega en la fase 7.

**Verificado:** `GET /health` → 200; ruta inexistente → 404 registrado como
WARN; preflight CORS → 200; `SIGTERM` → apagado limpio con código de salida 0.

### ✅ Fase 2 — Errores y capa HTTP

**Construido**

| Archivo | Qué hace |
|---|---|
| `core/errs/errs.go` | Errores de dominio tipados por `Kind`, con traducción a status HTTP |
| `core/validate/validate.go` | Valida structs por tags y traduce los fallos a `errs.Field` |
| `core/httpx/response.go` | `JSON`, `OK`, `Created`, `NoContent`, `Error`, `Paginated` |
| `core/httpx/request.go` | `Decode[T]` (parsea + valida), `ParsePagination` |
| `core/middleware/recover.go` | Recoverer propio: pánico → 500 con el JSON de la API |

**La frontera que define el paquete `errs`**

`Message` y `Fields` son públicos y viajan al cliente; `cause` es privado y solo
llega al log. Es una frontera de seguridad, no de estilo: un
`connection refused 10.0.3.14:5432` en la respuesta le regala la topología de la
red a un atacante. `errs.From` es la red que lo garantiza — cualquier error que
no sea de dominio se convierte en un 500 genérico, así que **filtrar algo al
cliente exige declararlo explícitamente**.

**Decisiones**

- **422 para validación, no 400.** El 400 significa "no te he entendido"; el 422,
  "te he entendido y no cumples las reglas". El frontend usa esa diferencia para
  saber si puede pintar errores por campo.
- **401 vs 403:** 401 es "no sé quién eres", 403 es "sé quién eres y no te dejo".
  Confundirlos manda a la pantalla de login a quien ya inició sesión.
- **`KindInternal` es el cero valor** de `Kind`: un `Error` mal construido acaba
  siendo un 500, que es la suposición segura.
- **`DisallowUnknownFields` activado.** Un `"passwrod"` mal escrito en el
  frontend da error inmediato en vez de crear un usuario sin contraseña.
- **Se serializa a un buffer antes de escribir la respuesta.** Si el encoder
  falla a mitad y ya habías enviado la cabecera, no hay forma de retractarse.
- **Solo se registran los 5xx en `httpx.Error`.** Los 4xx ya salen en la línea
  del `RequestLogger`; son respuestas normales, no incidencias.
- **El stack del pánico va dentro de la causa**, no en un log aparte, para no
  tener que cruzar dos entradas para entender qué pasó.
- **`Paginated` normaliza `nil` a `[]`**: un slice nil se serializa como `null`
  y un `data.map(…)` en el frontend revienta.
- **Los 404 y 405 del router** también salen como JSON: chi los devolvía en
  texto plano.

**Verificado:** 16 tests (`go test ./core/...`), incluidos los caminos de
JSON mal formado, campo desconocido, tipo incorrecto, cuerpo vacío, doble
objeto JSON, cuerpo sobredimensionado (413) y no filtración de la causa
interna. En el servidor real: `/noexiste` → 404 JSON con `request_id`,
`DELETE /health` → 405 JSON.

**Pendiente a propósito**

- El límite de cuerpo vive en `Decode`; en la fase 7 pasa a ser middleware para
  cubrir también las rutas que no decodifican JSON.
- Los mensajes de validación están en español fijo. Si algún día hace falta
  i18n, el punto de cambio es `validate.message`.

### ✅ Fase 3 — Container

**Construido**

| Archivo | Qué hace |
|---|---|
| `internal/container/container.go` | Construye la aplicación entera; `Close` en LIFO |
| `internal/modules/health/module.go` | Recibe `Checker`s: primera dependencia inyectada de verdad |
| `cmd/api/main.go` | Delega la construcción al container; `defer app.Close()` |

**El patrón que establece esta fase**

`health.Checker` está declarado **en el paquete que lo consume**, no junto a sus
implementaciones. Consecuencias concretas:

- El pool de base de datos de la fase 4 satisfará `Checker` sin importar
  `health` y sin saber que existe. La dependencia apunta *hacia* el consumidor.
- El interface tiene los 2 métodos que `health` usa, no los 20 de un pool. Por
  eso el doble de pruebas ocupa 8 líneas y no hace falta un Postgres para probar
  un endpoint que no toca la base de datos.

Las secciones de `New` (infraestructura → repositorios → servicios → módulos)
están ordenadas por dependencia. **Si alguna vez hay que subir una línea, es
señal de que una dependencia va en sentido contrario.**

**Decisiones**

- **`Close` en orden inverso (LIFO)**, como los `defer` de Go: si la caché se
  construyó sobre la conexión a la base de datos, cerrar la base de datos
  primero la deja cerrando sobre algo que ya no existe.
- **`Close` no se detiene en el primer fallo.** Acumula con `errors.Join`, que
  además devuelve `nil` con el slice vacío.
- **`fail()` cierra lo ya abierto** si `New` se rompe a mitad. Sin esto, quien
  llama recibe `nil` y nadie puede cerrar el pool que sí llegó a abrirse.
- **`defer app.Close()` va después de `defer stop()`** en `main`, para
  ejecutarse antes: los recursos se liberan mientras las señales siguen
  interceptadas.
- **`health` ejecuta las comprobaciones en paralelo** y con timeout de 2s. En
  serie los tiempos se suman; sin timeout, una base de datos colgada deja
  colgado el endpoint que el orquestador usa para decidir si reiniciarte.
- **503 y no 500** cuando algo está degradado: el servicio no está roto, está
  temporalmente incapaz. Es lo que un balanceador lee como "sácame de rotación".
- **El motivo del fallo no se publica** en `/health`, solo se registra: esa ruta
  suele estar expuesta sin autenticar. Misma frontera que `core/errs`.
- **El test del container vive en el paquete `container`**, no en
  `container_test`: comprueba el orden de liberación, que es una garantía del
  paquete y no un detalle.

**Verificado:** 27 tests, también con `-race` (health escribe en un map
compartido desde varias goroutines). El test de paralelismo confirma que 3
comprobaciones de 100 ms tardan ~100 ms, y el de timeout que una de 30 s se
corta a los 2 s.

**Pendiente a propósito**

- `onClose` y `fail` no tienen todavía ningún llamador: son el andamiaje que la
  fase 4 rellena. Sus tests sí los ejercitan.
- `/health` mezcla "¿estoy vivo?" con "¿puedo atender?". La fase 7 las separa en
  `/health` y `/ready`, porque un fallo temporal de la base de datos debe
  sacarte del balanceador, no provocar que te reinicien el contenedor.

### ✅ Fase 4 — Persistencia

**Construido**

| Archivo | Qué hace |
|---|---|
| `core/database/database.go` | `Open`, pool configurado, `Close`, `Stats`; implementa `health.Checker` |
| `core/database/model.go` | `Base` (UUID v7 + timestamps) y `SoftDelete` opcional |
| `core/database/errors.go` | GORM y códigos de Postgres → `core/errs` |
| `core/database/logger.go` | Adaptador del logger de GORM a `slog` |
| `core/database/tx.go` | `Session(ctx)` y `Tx(ctx, fn)`: unidad de trabajo por context |
| `core/database/migrate.go` | Runner de golang-migrate sobre el pool existente |
| `core/database/dbtest/` | Helper de tests de integración contra Postgres real |
| `migrations/` | `embed.FS` + primera migración (tabla `users`) |

**El mecanismo central: `Session(ctx)`**

Un repositorio **nunca** guarda un `*gorm.DB`; llama a `db.Session(ctx)`. Si el
context trae una transacción devuelve la transacción, y si no la conexión
normal. Así un método del repositorio vale igual suelto que dentro de una
transacción, **sin parámetro extra ni duplicación**. La alternativa —pasar un
`*gorm.DB` opcional— se filtra hacia arriba hasta que el service acaba
conociendo GORM.

`Tx` lo llama el **service**, no el repositorio: el repositorio no sabe qué
otras operaciones forman parte de la misma unidad de trabajo.

**Decisiones**

- **UUID v7, no v4.** Un v4 aleatorio dispersa las inserciones por todo el
  índice B-tree y lo fragmenta; el v7 lleva el tiempo en los bits altos, así que
  inserta al final como un autoincremental. De propina, ordenar por ID ordena
  por antigüedad.
- **`Tx` anidada se une a la existente**, no abre un SAVEPOINT: el código
  interior creería que su rollback deshace "su parte" cuando la exterior aún
  puede abortar todo.
- **`SkipDefaultTransaction: true`.** GORM envuelve cada escritura suelta en su
  propia transacción; quitarlo ahorra un BEGIN/COMMIT por operación.
- **`PrepareStmt: true`** para no reinspeccionar el catálogo en cada arranque.
- **Ping en `Open`.** `gorm.Open` es perezoso: sin el ping, una contraseña mal
  puesta no se detecta hasta la primera petición de un usuario real.
- **Índice único sobre `LOWER(email)`.** `Ana@x.com` y `ana@x.com` son la misma
  dirección para una persona. En la base de datos es el único sitio donde la
  comprobación no se puede saltar por una carrera entre dos peticiones.
- **El mensaje del 23505 es genérico.** Decir "ese correo ya está registrado"
  convierte el formulario de registro en un detector de cuentas.
- **`context.Canceled` → 400, no 500.** Casi siempre significa que el cliente
  cerró la conexión; como error interno llenaría el log de falsos positivos.
- **`ErrRecordNotFound` no se registra como error** en el adaptador de GORM: es
  la respuesta normal a "búscame por correo" y taparía los fallos reales.
- **Migraciones SQL versionadas, no `AutoMigrate`.** `AutoMigrate` no sabe
  renombrar una columna: ve una que sobra y otra que falta, crea la nueva vacía
  y deja la vieja con los datos. Y no tiene vuelta atrás.
- **`WithInstance` reutiliza el pool** en vez de abrir una segunda conexión con
  su propia cadena, que podría divergir.
- **Los tests de integración usan Postgres real, no mocks.** Un mock no habría
  detectado el índice funcional sobre `LOWER(email)`, ni el código 23505, ni que
  una transacción revierte de verdad.

**Defecto encontrado y corregido:** `logger.From` nunca devolvía `nil`, así que
la comprobación del adaptador de GORM siempre era cierta y su logger propio era
código muerto — las consultas fuera de una petición HTTP (migraciones, tareas de
fondo) se registraban por `slog.Default()` en vez de por el logger configurado.
Se añadió `logger.FromContext(ctx) (*slog.Logger, bool)`, que sí distingue
"había logger" de "te doy el global".

**Verificado:** 46 tests, también con `-race`. Los 18 de `core/database` corren
contra Postgres real. Extremo a extremo: migración aplicada (`schema_migrations`
en versión 1, no *dirty*), índices y constraints creados, `/health` devolviendo
`{"status":"ok","checks":{"database":{"status":"ok"}}}`, y el pool cerrándose en
el apagado.

**Pendiente a propósito**

- `TEST_DB_*` sin base disponible **salta** los tests en vez de fallarlos. CI
  deberá comprobar que no se saltan.
- Los tests de integración comparten la base `webbase_test` y hacen `TRUNCATE`
  al empezar, así que no pueden correr en paralelo entre paquetes.

### ✅ Fase 5 — Módulo de referencia: users

**Construido**

| Archivo | Qué hace |
|---|---|
| `internal/modules/users/model.go` | `User` y `Role`. Sin tags `json`: no debe serializarse |
| `internal/modules/users/dto.go` | `CreateRequest`, `UpdateRequest`, `Response` + `Normalize()` |
| `internal/modules/users/repository.go` | SQL, filtros, lista blanca de orden, escape de LIKE |
| `internal/modules/users/service.go` | Lógica de negocio; declara `Store` y `Hasher` |
| `internal/modules/users/handler.go` | HTTP: leer → llamar → escribir |
| `internal/modules/users/module.go` | Rutas bajo `/api/v1/users` |
| `core/password/password.go` | bcrypt con coste configurable |
| `core/httpx` | `PathUUID` y el gancho `Normalizer` |

**Esta es la plantilla canónica.** El generador de la fase 9 copia esta
estructura, así que los patrones de aquí son los que se replicarán.

**La separación modelo / DTO**

`User` **no tiene tags `json`** y `Response` **no tiene campo de contraseña**.
Con un solo struct habría que confiar en un `json:"-"` que cualquiera borra en
un refactor sin que falle un test. Con tipos separados, filtrar el hash exige
añadir el campo a mano.

**Decisiones**

- **Punteros en `UpdateRequest`.** Distinguen "no lo menciones" (nil) de
  "ponlo vacío" (`""`). Sin ellos, un PATCH que solo cambia el rol borraría el
  nombre. Es la diferencia entre PATCH y PUT.
- **El correo no es actualizable.** Cambiarlo cambia la identidad de acceso;
  necesita verificar la dirección nueva, que es un flujo propio.
- **Lista blanca de ordenación.** `ORDER BY` no admite parámetros: el nombre de
  la columna se concatena literal en el SQL. El cliente envía una **clave**, el
  SQL sale del mapa. Una clave desconocida cae en el orden por defecto.
- **Escape de `%` y `_` en las búsquedas.** Sin ello, buscar `100%` devuelve la
  tabla entera. No es un agujero —el valor va parametrizado— pero sí un
  resultado incorrecto y desconcertante.
- **`Select(...)` explícito en `Update`.** Sin él GORM escribe todas las
  columnas, y un `password_hash` vacío borraría la contraseña.
- **`RowsAffected == 0` → 404** en `Update` y `Delete`. GORM no considera un
  error afectar a cero filas; sin la comprobación, borrar dos veces devolvería
  204 las dos.
- **Nada de transacciones en este service.** Cada operación es una sola
  escritura. La tentación es usarla para "comprobar que el correo no existe y
  luego insertar", pero eso es una carrera que ninguna transacción impide en el
  aislamiento por defecto: lo impide el índice único. El primer uso legítimo de
  `Tx` llega en la fase 6 (rotar un refresh token).
- **El interface se llama `Store`, no `Repository`.** Igual que `io.Reader` y
  no `FileInterface`: el nombre describe el papel que cumple, no quién lo
  implementa.
- **`Hasher` como interface** por una razón medible: bcrypt tarda ~60 ms a
  propósito, y un test que cree veinte usuarios se iría a más de un segundo solo
  cifrando.
- **Los filtros desconocidos se ignoran**, no dan 422: rechazarlos rompe a los
  clientes en cuanto cambias las opciones disponibles.

**Defecto encontrado y corregido:** `httpx.Decode` validaba **antes** de que el
service pudiera normalizar, así que un correo pegado con espacios
(`"  ana@ejemplo.com "` — lo que hace cualquiera al copiar) se rechazaba con un
422 incomprensible, y el `TrimSpace` del service llegaba tarde. Se añadió el
gancho `httpx.Normalizer`: si un DTO declara `Normalize()`, `Decode` lo llama
**antes** de validar. Es el equivalente a un transform pipe de NestJS.

**Verificado:** 130 tests, también con `-race`.

- `service_test.go` — sin base de datos, con dobles. Prueba decisiones:
  normalización, rol por defecto, PATCH parcial, propagación de errores. El
  doble de `Hasher` usa sha256 y no `"hash("+plain+")"`, porque un doble que
  incrusta el texto en claro haría pasar por bueno un código que sí lo filtra.
- `repository_test.go` — contra Postgres. Prueba lo que solo Postgres sabe:
  índice insensible a mayúsculas, orden real, total del paginador coherente con
  el filtro, `%` tratado como literal.
- `handler_test.go` — pila completa router→Postgres. Incluye que la respuesta no
  contenga `password`, `$2a$` ni el texto en claro.

Extremo a extremo: alta con espacios y mayúsculas normalizada a
`ana@ejemplo.com`, duplicado con distinta caja → 409 `email_taken`, PATCH
parcial conservando el nombre, `email` en PATCH → 422 campo desconocido,
`?sort=email; DROP TABLE users` → 200 con la tabla intacta, doble DELETE →
204 y luego 404.

**Pendiente a propósito**

- **Las rutas están sin proteger**: cualquiera puede crear un admin. La fase 6
  añade el middleware de autenticación, que se aplica en `module.go`.
- `ByEmail` no lo usa nadie todavía; es para el login de la fase 6.

### ✅ Fase 6 — Autenticación

**Construido**

| Archivo | Qué hace |
|---|---|
| `core/identity/identity.go` | Quién hace la petición; viaja en el context |
| `core/token/jwt.go` | Emite y verifica los access tokens |
| `core/token/opaque.go` | Refresh tokens aleatorios + hash SHA-256 |
| `core/middleware/auth.go` | `RequireAuth`, `RequireRole`, `OptionalAuth` |
| `internal/modules/auth/` | register, login, refresh, logout, logout-all, me |
| `migrations/000002_*` | Tabla `refresh_tokens` |
| `users/module.go`, `users/service.go` | Rutas protegidas + reglas de propiedad |

**Rutas**

```
PÚBLICAS   POST /api/v1/auth/register   fuerza rol "user"
           POST /api/v1/auth/login
           POST /api/v1/auth/refresh    su credencial es el refresh token
           POST /api/v1/auth/logout

SESIÓN     GET  /api/v1/auth/me
           POST /api/v1/auth/logout-all
           GET  /api/v1/users/{id}      dueño o admin
           PATCH /api/v1/users/{id}     dueño o admin; el rol solo admin

ADMIN      POST/GET /api/v1/users · DELETE /api/v1/users/{id}
```

**Por qué dos tipos de token**

Un JWT **no se puede revocar**: una vez firmado vale hasta que caduca. Por eso
el access token dura 15 minutos — es la ventana máxima de un token robado. El
refresh token dura 7 días, vive en la base de datos (**sí** se puede revocar) y
su único poder es pedir un access token nuevo.

**Decisiones**

- **`WithValidMethods` al verificar.** Sin ello la librería acepta el algoritmo
  que el atacante escriba en el token: `alg:none` (sin firma) o confusión
  RS256/HS256. Hay test para el primero.
- **Refresh tokens hasheados con SHA-256, no bcrypt.** Son 256 bits aleatorios,
  no una contraseña elegida por una persona: no hay diccionario que probar, así
  que la lentitud de bcrypt no protege de nada. Y bcrypt usa una sal distinta
  por hash, así que no se podría **indexar ni buscar**, que es justo lo que hace
  falta.
- **Rotación en cada refresco + detección de reutilización.** Un token robado
  sirve una sola vez; cuando el dueño legítimo usa el suyo se descubre el robo y
  se cierran **todas** las sesiones del usuario.
- **`RegisterRequest` no tiene campo `role`.** No basta con ignorarlo: el campo
  debe no existir para que `DisallowUnknownFields` lo rechace y quede constancia
  del intento.
- **Trabajo en balde en el login fallido.** Si el correo no existe se cifra
  igualmente, porque si no la respuesta llegaría en microsegundos frente a los
  ~60 ms de bcrypt, y el reloj delataría qué cuentas existen aunque el mensaje
  sea el mismo.
- **Un solo error para todo login fallido** (`invalid_credentials`): distinguir
  "no existe" de "contraseña mal" convierte el login en un detector de cuentas.
- **`token_expired` sí se distingue** de `token inválido`: el cliente necesita
  saber que debe refrescar en vez de mandar al usuario al login, y esa
  información ya está en su propio token.
- **`Use` al principio del bloque de rutas**, no ruta por ruta: al añadir una
  nueva queda protegida por omisión en lugar de quedar abierta por olvido.
- **La propiedad se comprueba en el service, no en un middleware.** Depende de
  comparar el `{id}` de la URL con quien llama, y eso es una regla del dominio;
  un middleware solo ve la petición, no el recurso.
- **Nadie se asciende a sí mismo:** `canAccess` permite editarte, pero cambiar
  el rol exige ser admin. Es el agujero clásico de una autorización que se queda
  en "¿es el dueño?" sin mirar **qué** se está cambiando.
- **`JWT_SECRET` sin valor por defecto.** En producción el arranque falla; en
  desarrollo se genera uno temporal y se avisa, porque cada reinicio invalida las
  sesiones.
- **`/me` lee de la base de datos**, no de las claims: un cambio de nombre debe
  verse sin esperar a que caduque el token.

**Defecto encontrado y corregido:** la revocación masiva por reutilización se
ejecutaba **dentro** de la transacción de `Refresh`, que acto seguido devuelve un
error — y ese error provoca el `ROLLBACK` que **deshacía la propia medida de
seguridad**. El test lo destapó: `sesiones_cerradas=1` y la sesión legítima
seguía viva. Ahora se anota dentro y se revoca fuera, ya con la transacción
cerrada.

**Verificado:** 173 tests, también con `-race`. Incluyen `alg:none`, token
firmado con otra clave, token manipulado byte a byte, otro emisor, caducado,
cabeceras mal formadas, `bearer` en minúsculas, las cinco rutas de users sin
token, escalada de privilegios por PATCH, rotación, reutilización y
transaccionalidad (tras refrescar debe quedar **exactamente una** sesión viva).

Extremo a extremo: registro con `role:"admin"` → 422 campo desconocido; `/users`
sin token → 401, con token de usuario → 403; login con contraseña mala y con
correo inexistente → **respuestas idénticas**; rotación confirmada; reutilizar
el token viejo → 401 y el legítimo también deja de valer; dos avisos
`reutilizado` en el log.

**Pendiente a propósito**

- **No hay rate limiting en el login.** Es la fase 7, y hasta entonces la fuerza
  bruta solo está frenada por el coste de bcrypt.
- Los refresh tokens caducados no se limpian solos: `DeleteExpired` existe pero
  no lo llama nadie. Necesita una tarea periódica.
- No hay verificación de correo ni recuperación de contraseña.
- El primer administrador hay que crearlo a mano en la base de datos: el
  registro siempre da rol `user` y crear admins exige ser admin.

### ✅ Fase 7 — Transversales

**Construido**

| Archivo | Qué hace |
|---|---|
| `core/ratelimit/ratelimit.go` | Cubo de fichas por clave, con limpieza de inactivos |
| `core/middleware/ratelimit.go` | `RateLimit` + `ByIP` / `ByUser`; 429 con `Retry-After` |
| `core/middleware/limits.go` | `Timeout` (plazo del context) y `MaxBodySize` |
| `core/middleware/security.go` | Cabeceras de seguridad, HSTS opcional |
| `internal/modules/health/module.go` | Separación `/health` (vida) vs `/ready` (disponibilidad) |

**La distinción `/health` vs `/ready`**

```
/health  ¿el proceso está vivo?       → si falla, REINÍCIAME
/ready   ¿puede atender peticiones?   → si falla, SÁCAME DEL BALANCEADOR
```

`/health` **no comprueba nada** a propósito. Si mirase la base de datos, un
corte de red de treinta segundos haría que el orquestador reiniciara todas las
réplicas a la vez; al volver se encontrarían el mismo corte y volverían a
reiniciarse — un bucle de reinicios por un fallo del que la aplicación se habría
recuperado sola. Hay test para eso.

**Orden final de la cadena de middleware**

```
RealIP* → RequestID → RequestLogger → Recoverer → SecurityHeaders
       → CORS → RateLimit → MaxBodySize → Timeout        (* si TrustProxy)
```

**Decisiones**

- **Cubo de fichas, no contador por ventana.** El cubo admite ráfagas de un
  cliente que llevaba rato parado; un contador por ventana fija deja pasar el
  doble del límite justo en el cambio de ventana.
- **Dos limitadores separados**, general y de autenticación. Si compartieran
  cubo, navegar mucho gastaría la cuota de login y acabarías sin poder entrar.
- **`/logout` queda fuera del límite estricto**: no prueba credenciales, y no
  poder cerrar sesión es peor que el abuso que evitaría.
- **Goroutine de limpieza obligatoria.** Sin ella el mapa crece con cada IP
  vista: fuga de memoria lenta y, además, vector de ataque con direcciones
  falsificadas. `Close` es idempotente porque se llama desde un `defer`.
- **`RATE_LIMIT_TTL` debe ser mayor que el tiempo de recarga del cubo:** olvidar
  a un cliente le devuelve el cubo lleno, así que con un TTL corto esperar a que
  te olviden sería más rápido que esperar a recargar.
- **`Timeout` fija el plazo del context, no bufferiza.** `http.TimeoutHandler`
  garantizaría una respuesta aunque el handler ignore el context, pero para
  poder descartar lo que escribiera tarde tiene que guardar la respuesta **entera
  en memoria**: adiós al streaming. Se acepta el intercambio, y hay un test que
  lo documenta.
- **`HTTP_WRITE_TIMEOUT` (20s) > `HTTP_REQUEST_TIMEOUT` (10s).** Al revés, el
  servidor corta la conexión antes de que el handler pueda responder y el cliente
  ve una conexión rota en vez del error.
- **`MaxBodySize` como middleware además del límite de `Decode`:** el de `Decode`
  solo cubre las rutas que decodifican JSON, y aquí sí hay `ResponseWriter`, así
  que `MaxBytesReader` puede cerrar la conexión.
- **`Retry-After` redondeado hacia arriba**, mínimo 1: hacia abajo, un cliente
  obediente reintentaría justo antes de tiempo y se llevaría otro 429.
- **CSP `default-src 'none'`** — una API JSON no carga nada. Si algún día sirve
  HTML, esta cabecera necesita mucho más matiz.
- **HSTS desactivado por defecto.** Activarla sin certificado válido deja a los
  navegadores negándose a conectar y no se puede retirar antes de que caduque.

**Defecto encontrado y corregido:** `Limiter.Retry` usaba `Reserve()` +
`Cancel()` para consultar la espera, y **consumía la ficha**. `Cancel()` solo
restituye si el momento reservado aún no ha llegado, y cuando hay fichas
disponibles ese momento es *ahora*, así que para cuando se llama ya ha pasado.
Consultar cuánto faltaba costaba justo la ficha por la que se preguntaba. Ahora
usa `Tokens()`, que lee el estado sin tocarlo.

**Verificado:** 215 tests, también con `-race` (el limitador se comparte entre
todas las peticiones). Extremo a extremo: las cinco cabeceras de seguridad
presentes; `/health` 200 sin `checks` y `/ready` 200 con `database`; nueve logins
seguidos → `401 401 401 401 401 429 429 429 429` con `Retry-After: 6`; cuerpo de
1,2 MB → 413 `payload_too_large` y uno normal → 201; y el cierre en LIFO exacto
(auth → general → base de datos).

**Pendiente a propósito**

- ⚠️ **El rate limiting es en memoria: no sirve con varias réplicas.** Tres
  instancias con 120/min dejan pasar 360/min, y un reinicio borra los contadores.
  `middleware.Limiter` es un interface justo para que cambiarlo por Redis sea una
  línea en el container.
- `ByUser` no lo usa ninguna ruta todavía; está listo para las caras.
- No hay bloqueo de cuenta tras N intentos fallidos: solo límite por IP. Bloquear
  por cuenta permitiría que un atacante dejara fuera a un usuario a propósito.

### ⬜ Fase 8 — Tests

Formalizar lo que ya existe: que CI compruebe que los tests de integración **no
se saltan**, cobertura, y un helper que levante la aplicación entera para
pruebas de extremo a extremo.
