package httpx

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/SwodLore/web-base/core/errs"
	"github.com/SwodLore/web-base/core/validate"
)

// MaxBodyBytes es el tamaño máximo del cuerpo de una petición JSON.
//
// Sin este límite, cualquiera puede enviar un JSON de varios gigabytes y el
// decoder lo cargará entero en memoria hasta tumbar el proceso. 1 MiB sobra
// para un DTO; las subidas de ficheros necesitarán su propia ruta con su propio
// límite.
const MaxBodyBytes int64 = 1 << 20

// Decode lee el cuerpo JSON de la petición en un T y lo valida.
//
// Es el equivalente al ValidationPipe de NestJS: parsear y validar son un solo
// paso, porque separarlos invita a olvidar el segundo.
//
//	type createUser struct {
//	    Email    string `json:"email"    validate:"required,email"`
//	    Password string `json:"password" validate:"required,min=8"`
//	}
//
//	dto, err := httpx.Decode[createUser](r)
//	if err != nil {
//	    httpx.Error(w, r, err)
//	    return
//	}
//
// Todos los errores que devuelve son ya errores de dominio con su status
// correcto, así que el handler solo tiene que pasárselos a Error.
func Decode[T any](r *http.Request) (T, error) {
	var v T

	if err := requireJSON(r); err != nil {
		return v, err
	}

	// MaxBytesReader corta la lectura al superar el límite, en lugar de leer
	// todo y comprobar después: el objetivo es no llegar a tener los bytes en
	// memoria. El primer argumento es el ResponseWriter, que solo usa para
	// cerrar la conexión; nil es válido y aquí no hace falta.
	body := http.MaxBytesReader(nil, r.Body, MaxBodyBytes)

	dec := json.NewDecoder(body)

	// Rechaza campos que el DTO no declara. Convierte un "passwrod" mal escrito
	// en el frontend en un error inmediato y explícito, en vez de en un usuario
	// creado silenciosamente sin contraseña. Si algún día necesitas aceptar
	// campos desconocidos por compatibilidad, esta es la línea que se quita.
	dec.DisallowUnknownFields()

	if err := dec.Decode(&v); err != nil {
		return v, decodeError(err)
	}

	// Decode se detiene al terminar el primer valor JSON e ignora lo que venga
	// detrás: `{"a":1}{"b":2}` pasaría sin queja. Un segundo Decode debe
	// devolver io.EOF; cualquier otra cosa significa que había más contenido.
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return v, errs.BadRequest("el cuerpo debe contener un único objeto JSON")
	}

	// La normalización va ANTES de validar, y el orden es lo único que importa
	// aquí. Un usuario que pega "  ana@ejemplo.com " en un formulario envía un
	// correo perfectamente válido con espacios alrededor; validarlo primero lo
	// rechaza con un 422 incomprensible, y cualquier limpieza posterior en el
	// service ya llega tarde.
	if n, ok := any(&v).(Normalizer); ok {
		n.Normalize()
	}

	if err := validate.Struct(v); err != nil {
		return v, err
	}

	return v, nil
}

// Normalizer lo implementan los DTO que necesitan limpiar sus datos antes de
// validarse: recortar espacios, pasar un correo a minúsculas, quitar guiones de
// un teléfono.
//
// Es el equivalente a un transform pipe de NestJS. Decode lo detecta solo, así
// que basta con declarar el método:
//
//	func (r *CreateRequest) Normalize() {
//	    r.Email = strings.ToLower(strings.TrimSpace(r.Email))
//	    r.Name  = strings.TrimSpace(r.Name)
//	}
//
// El método debe ir sobre el PUNTERO —Decode llama a &v— porque tiene que
// modificar el struct, no una copia.
type Normalizer interface {
	Normalize()
}

// requireJSON comprueba el Content-Type.
//
// Un cuerpo ausente se acepta aquí y falla luego en el decoder con un mensaje
// más claro ("el cuerpo está vacío") que "falta el Content-Type".
func requireJSON(r *http.Request) error {
	ct := r.Header.Get("Content-Type")
	if ct == "" {
		return nil
	}

	// ParseMediaType separa el tipo de sus parámetros: "application/json;
	// charset=utf-8" es perfectamente válido y una comparación directa con
	// "application/json" lo rechazaría.
	mt, _, err := mime.ParseMediaType(ct)
	if err != nil || mt != "application/json" {
		return errs.BadRequest("el Content-Type debe ser application/json")
	}
	return nil
}

// decodeError traduce los errores del decoder a mensajes que le sirvan a quien
// está integrando contra la API.
//
// El encoding/json devuelve textos pensados para el programador de Go
// ("json: cannot unmarshal string into Go struct field .age of type int"), que
// filtran nombres internos y no ayudan a nadie del otro lado del cable.
func decodeError(err error) error {
	var (
		syntaxErr *json.SyntaxError
		typeErr   *json.UnmarshalTypeError
		maxErr    *http.MaxBytesError
	)

	switch {
	case errors.Is(err, io.EOF):
		return errs.BadRequest("el cuerpo de la petición está vacío")

	case errors.Is(err, io.ErrUnexpectedEOF):
		return errs.BadRequest("el JSON está incompleto")

	case errors.As(err, &syntaxErr):
		return errs.BadRequest("JSON mal formado en el carácter %d", syntaxErr.Offset)

	case errors.As(err, &typeErr):
		if typeErr.Field != "" {
			return errs.Validation(errs.Field{
				Field:   typeErr.Field,
				Message: fmt.Sprintf("debe ser de tipo %s", jsonTypeName(typeErr.Type.String())),
			})
		}
		return errs.BadRequest("el JSON no tiene la forma esperada")

	case errors.As(err, &maxErr):
		return errs.PayloadTooLarge("el cuerpo no puede superar %d KB", MaxBodyBytes/1024)

	// encoding/json no expone un tipo para este caso, solo un texto. Es feo,
	// pero la alternativa es devolver un mensaje genérico y dejar al cliente
	// adivinando qué campo sobra.
	case strings.HasPrefix(err.Error(), "json: unknown field "):
		name := strings.Trim(strings.TrimPrefix(err.Error(), "json: unknown field "), `"`)
		return errs.Validation(errs.Field{
			Field:   name,
			Message: "campo desconocido",
		})

	default:
		return errs.BadRequest("no se pudo leer el cuerpo de la petición")
	}
}

// jsonTypeName traduce el nombre del tipo de Go al del tipo JSON equivalente.
// Al cliente no le dice nada "int64"; sí le dice algo "número".
func jsonTypeName(goType string) string {
	switch {
	case strings.HasPrefix(goType, "int"), strings.HasPrefix(goType, "uint"),
		strings.HasPrefix(goType, "float"):
		return "número"
	case goType == "string":
		return "texto"
	case goType == "bool":
		return "booleano"
	case strings.HasPrefix(goType, "[]"):
		return "lista"
	default:
		return goType
	}
}

// PathUUID lee un parámetro de la ruta y lo interpreta como UUID.
//
//	id, err := httpx.PathUUID(r, "id")   // para la ruta /users/{id}
//
// Sin esto, cada handler repetiría el mismo bloque de parseo y comprobación, y
// tarde o temprano alguno devolvería un 500 —o peor, un uuid.Nil silencioso—
// ante un identificador mal escrito en la URL, que es culpa del cliente y
// merece un 400.
func PathUUID(r *http.Request, name string) (uuid.UUID, error) {
	raw := chi.URLParam(r, name)
	if raw == "" {
		return uuid.Nil, errs.BadRequest("falta el parámetro %q en la ruta", name)
	}

	id, err := uuid.Parse(raw)
	if err != nil {
		return uuid.Nil, errs.BadRequest("%q no es un identificador válido", name).Wrap(err)
	}

	// uuid.Parse acepta el UUID cero, que es sintácticamente correcto pero
	// nunca identifica a nada: ninguna fila lo tiene. Devolver "no encontrado"
	// tras consultar la base de datos sería malgastar una consulta.
	if id == uuid.Nil {
		return uuid.Nil, errs.BadRequest("%q no es un identificador válido", name)
	}

	return id, nil
}

// Pagination son los parámetros de paginación de una petición de listado.
type Pagination struct {
	Page    int
	PerPage int
}

// Offset es el número de registros a saltar. Es lo que espera GORM en .Offset().
func (p Pagination) Offset() int { return (p.Page - 1) * p.PerPage }

// Limit es el número de registros a devolver. Es lo que espera GORM en .Limit().
func (p Pagination) Limit() int { return p.PerPage }

const (
	defaultPerPage = 20
	maxPerPage     = 100
)

// ParsePagination lee ?page= y ?per_page= de la query.
//
// No devuelve error a propósito: un ?page=abc es un parámetro ignorable, no un
// motivo para rechazar la petición. Los valores absurdos se corrigen en
// silencio hacia algo razonable.
//
// El tope de per_page no es cosmético: sin él, un ?per_page=1000000 hace que la
// base de datos materialice un millón de filas por una sola petición.
func ParsePagination(r *http.Request) Pagination {
	q := r.URL.Query()

	page := atoiOr(q.Get("page"), 1)
	if page < 1 {
		page = 1
	}

	perPage := atoiOr(q.Get("per_page"), defaultPerPage)
	switch {
	case perPage < 1:
		perPage = defaultPerPage
	case perPage > maxPerPage:
		perPage = maxPerPage
	}

	return Pagination{Page: page, PerPage: perPage}
}

func atoiOr(s string, fallback int) int {
	n, err := strconv.Atoi(s)
	if err != nil {
		return fallback
	}
	return n
}
