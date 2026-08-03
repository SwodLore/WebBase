# Tu primer módulo

Vamos a añadir un CRUD de artículos a la API. El generador escribe el esqueleto;
tú pones los campos y las reglas.

Al terminar tendrás cinco endpoints funcionando, con validación, paginación,
autenticación y sus tests.

---

## 1. Generar (10 segundos)

```bash
webbase g module posts
```

> Si no lo has instalado con `make install`, usa `make generate NAME=posts` o
> `go run ./cmd/webbase g module posts`.

Nueve archivos:

```
internal/modules/posts/
├── model.go          la entidad, tal y como vive en la base de datos
├── dto.go            lo que entra y lo que sale por el cable
├── repository.go     SQL: consultas, filtros, orden
├── service.go        la lógica de negocio
├── handler.go        HTTP: leer, llamar, escribir
├── module.go         las rutas
└── service_test.go   tests sin base de datos

migrations/
├── 000003_create_posts_table.up.sql
└── 000003_create_posts_table.down.sql
```

Todos los nombres —paquete, tipo, variable, tabla, ruta— salen de esa palabra.
Da igual cómo la escribas: `post`, `posts`, `Post` y `POST` producen lo mismo.

> ¿Quieres ver qué haría sin que escriba nada? `--dry-run`.

## 2. Cablearlo (1 minuto)

Esto el generador **no** lo hace, y es a propósito: `container.go` es el índice
legible de la aplicación, y una herramienta que lo edita sola acaba
desordenándolo. Son tres líneas, y el comando te las ha impreso.

En `internal/container/container.go`:

```go
import "github.com/tuusuario/miapp/internal/modules/posts"

// ─── Repositorios ───
postRepo := posts.NewRepository(db)

// ─── Servicios ───
postSvc := posts.NewService(postRepo)

// ─── Módulos ───
posts.NewModule(posts.NewHandler(postSvc), jwt),
```

Comprueba que compila:

```bash
go build ./...
```

Si te has dejado una línea, **no compila**. Esa es la ventaja de no tener un
contenedor de dependencias por reflexión: el error sale ahora y no al arrancar.

## 3. Los campos (2 minutos)

Hay tres sitios que describen la misma entidad, y los tres tienen que coincidir.
Busca los `TODO`.

### La tabla — `migrations/000003_create_posts_table.up.sql`

```sql
CREATE TABLE posts (
    id         UUID        PRIMARY KEY,

    title      TEXT        NOT NULL,
    body       TEXT        NOT NULL,
    slug       TEXT        NOT NULL,
    published  BOOLEAN     NOT NULL DEFAULT false,

    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),

    CONSTRAINT posts_title_not_blank CHECK (length(trim(title)) > 0)
);

CREATE UNIQUE INDEX posts_slug_key ON posts (lower(slug));
CREATE INDEX posts_created_at_idx ON posts (created_at DESC);
```

Ese índice único no es cosmético: es la **única** forma de garantizar que dos
peticiones simultáneas no creen el mismo slug. Comprobarlo antes con un `SELECT`
es una condición de carrera, y con tráfico real ocurre.

### El modelo — `internal/modules/posts/model.go`

```go
type Post struct {
	database.Base

	Title     string
	Body      string
	Slug      string
	Published bool
}
```

`database.Base` aporta `ID` (UUID v7), `CreatedAt` y `UpdatedAt`. El struct **no
lleva tags `json`** a propósito: no debe serializarse nunca hacia el cliente.

### Lo que cruza el cable — `internal/modules/posts/dto.go`

```go
type CreateRequest struct {
	Title string `json:"title" validate:"required,min=3,max=200"`
	Body  string `json:"body"  validate:"required"`
	Slug  string `json:"slug"  validate:"required,min=3,max=200,alphanum"`
}

func (r *CreateRequest) Normalize() {
	r.Title = strings.TrimSpace(r.Title)
	r.Body = strings.TrimSpace(r.Body)
	r.Slug = strings.ToLower(strings.TrimSpace(r.Slug))
}

type UpdateRequest struct {
	Title     *string `json:"title"     validate:"omitempty,min=3,max=200"`
	Body      *string `json:"body"      validate:"omitempty"`
	Published *bool   `json:"published"`
}

type Response struct {
	ID        uuid.UUID `json:"id"`
	Title     string    `json:"title"`
	Body      string    `json:"body"`
	Slug      string    `json:"slug"`
	Published bool      `json:"published"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}
```

Tres detalles que importan:

- **`Response` es un tipo aparte del modelo.** Lo que no está aquí no se puede
  filtrar por descuido. Es la misma razón por la que la contraseña de un usuario
  nunca ha salido en una respuesta.
- **Los campos de `UpdateRequest` son punteros.** Distinguen "no lo menciones"
  (`nil`) de "ponlo vacío" (`""`). Sin ellos, un PATCH que solo cambia el título
  borraría el cuerpo.
- **`Normalize()` se ejecuta ANTES de validar.** Por eso un slug con espacios
  alrededor se acepta en vez de rechazarse con un 422 incomprensible.

No olvides actualizar `NewResponse` con los campos nuevos.

## 4. El resto (1 minuto)

En `repository.go`, añade lo que se puede ordenar y por dónde se busca:

```go
var sortableColumns = map[string]string{
	"created_at":  "created_at ASC",
	"-created_at": "created_at DESC",
	"title":       "title ASC",
	"-title":      "title DESC",
}

func (r *Repository) applyFilter(q *gorm.DB, f Filter) *gorm.DB {
	if s := strings.TrimSpace(f.Search); s != "" {
		patron := "%" + escapeLike(s) + "%"
		q = q.Where("title ILIKE ? OR body ILIKE ?", patron, patron)
	}
	return q
}
```

**La lista blanca de ordenación es seguridad, no comodidad.** `ORDER BY` no
admite parámetros: el nombre de la columna se concatena literalmente en el SQL.
Del cliente solo llega una *clave*; el SQL sale de tu mapa.

Y en `Update`, enumera las columnas que se escriben:

```go
Select("title", "body", "published", "updated_at")
```

Sin ese `Select`, GORM escribiría **todas**, y un campo vacío en el struct
borraría el dato guardado.

## 5. Probar

```bash
make test
make run
```

```bash
# Necesitas una sesión: las rutas generadas exigen autenticación.
TOKEN=$(curl -s -X POST localhost:8080/api/v1/auth/login \
  -H 'Content-Type: application/json' \
  -d '{"email":"tu@correo.com","password":"tu-contraseña"}' | jq -r .access_token)

curl -X POST localhost:8080/api/v1/posts \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"title":"Hola","body":"Mi primer artículo","slug":"hola"}'

curl "localhost:8080/api/v1/posts?sort=-created_at&per_page=10" \
  -H "Authorization: Bearer $TOKEN"
```

Y en la documentación:

```bash
make docs     # regenera la especificación con el módulo nuevo
```

<http://localhost:8080/swagger>

---

## Lo que probablemente necesites después

### Que solo el autor pueda editar

La propiedad **no** es un middleware: depende de comparar el recurso con quien
llama, y un middleware solo ve la petición. Va en el service:

```go
func (s *Service) UpdateFor(ctx context.Context, id uuid.UUID, req UpdateRequest) (*Post, error) {
	post, err := s.store.ByID(ctx, id)
	if err != nil {
		return nil, err
	}

	caller, ok := identity.From(ctx)
	if !ok || (caller.UserID != post.AuthorID && caller.Role != "admin") {
		return nil, errs.Forbidden("solo el autor puede editar este artículo")
	}

	return s.Update(ctx, id, req)
}
```

Mira `users.canAccess` y `users.UpdateFor` para el patrón completo, incluido el
caso de "puedes editarte, pero no ascenderte".

### Que algunas rutas sean públicas

En `module.go`, saca el bloque **antes** del `Use`:

```go
r.Route("/api/v1/posts", func(r chi.Router) {
	// Públicas: leer artículos publicados no necesita sesión.
	r.Get("/", m.handler.list)
	r.Get("/{id}", m.handler.get)

	// El resto sí.
	r.Group(func(r chi.Router) {
		r.Use(middleware.RequireAuth(m.verifier))
		r.Post("/", m.handler.create)
		r.Patch("/{id}", m.handler.update)
		r.Delete("/{id}", m.handler.destroy)
	})
})
```

### Que un slug repetido dé un 409 claro

En `Create`, traduce el error de PostgreSQL:

```go
err := r.db.Session(ctx).Create(e).Error

if database.IsUniqueViolation(err) && database.ConstraintName(err) == "posts_slug_key" {
	return errs.Conflict("ya existe un artículo con ese slug").
		WithCode("slug_taken").
		Wrap(err)
}

return database.Translate(err, resource)
```

### Que varias escrituras sean atómicas

Solo si de verdad son varias. Añade el gestor de transacciones al service:

```go
type TxManager interface {
	Tx(ctx context.Context, fn func(ctx context.Context) error) error
}
```

`*database.DB` lo satisface; se inyecta desde el container. Dentro de `Tx`, los
repositorios se unen solos a la transacción — no hay que pasarles nada, porque
`db.Session(ctx)` la encuentra en el context.

**No** la uses para "comprobar que no existe y luego insertar": eso es una
carrera que ninguna transacción impide en el nivel de aislamiento por defecto.
Lo impide el índice único.

### Añadir una columna más adelante

```bash
webbase migrate create add_views_to_posts
```

Escribe el `.up.sql` y el `.down.sql`, actualiza el modelo y el DTO, y
`make migrate`.

---

## Dónde mirar cuando dudes

`internal/modules/users` es el módulo de referencia: tiene todo lo anterior
—propiedad, roles, conflictos, normalización— y está comentado explicando por
qué cada cosa es como es. El generador copia justamente su estructura.
