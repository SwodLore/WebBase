package users

import (
	"context"
	"strings"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/SwodLore/web-base/core/database"
	"github.com/SwodLore/web-base/core/errs"
	"github.com/SwodLore/web-base/core/httpx"
)

// Comprobación en tiempo de compilación de que el repositorio cumple lo que el
// service espera de él. El interface Store está declarado en service.go, junto
// a quien lo usa.
var _ Store = (*Repository)(nil)

// Repository guarda y recupera usuarios de PostgreSQL.
//
// No contiene ninguna decisión de negocio: no valida, no cifra, no comprueba
// permisos. Traduce entre el dominio y SQL, nada más. Todo lo que sea "esto se
// puede o no se puede hacer" pertenece al service.
type Repository struct {
	db *database.DB
}

func NewRepository(db *database.DB) *Repository {
	return &Repository{db: db}
}

// El recurso, para los mensajes de "no encontrado".
const resource = "usuario"

// Create inserta un usuario. El ID lo genera el hook BeforeCreate.
func (r *Repository) Create(ctx context.Context, u *User) error {
	err := r.db.Session(ctx).Create(u).Error

	// La unicidad del correo la garantiza el índice users_email_key, no una
	// consulta previa. Comprobar antes de insertar sería una condición de
	// carrera: entre el SELECT y el INSERT cabe otra petición idéntica, y con
	// suficiente tráfico eso ocurre de verdad.
	//
	// Aquí sí damos un mensaje específico —y no el genérico de
	// database.Translate— porque en un alta de usuario saber qué campo choca es
	// necesario para poder corregirlo.
	if database.IsUniqueViolation(err) && database.ConstraintName(err) == "users_email_key" {
		return errs.Conflict("ese correo ya está registrado").
			WithCode("email_taken").
			Wrap(err)
	}

	return database.Translate(err, resource)
}

// ByID busca un usuario por su identificador.
func (r *Repository) ByID(ctx context.Context, id uuid.UUID) (*User, error) {
	var u User
	err := r.db.Session(ctx).First(&u, "id = ?", id).Error
	if err != nil {
		return nil, database.Translate(err, resource)
	}
	return &u, nil
}

// ByEmail busca un usuario por su correo, sin distinguir mayúsculas.
//
// El filtro usa LOWER(email) para poder aprovechar el índice users_email_key,
// que es funcional. Un `WHERE email ILIKE $1` daría el mismo resultado pero
// obligaría a recorrer la tabla entera: el índice está sobre LOWER(email), no
// sobre email, así que solo lo usa quien filtra exactamente por esa expresión.
//
// Lo usará el login de la fase 6.
func (r *Repository) ByEmail(ctx context.Context, email string) (*User, error) {
	var u User
	err := r.db.Session(ctx).
		Where("LOWER(email) = LOWER(?)", strings.TrimSpace(email)).
		First(&u).Error
	if err != nil {
		return nil, database.Translate(err, resource)
	}
	return &u, nil
}

// Filter son los criterios de búsqueda de un listado.
type Filter struct {
	// Search busca en el nombre y en el correo.
	Search string
	// Role filtra por rol exacto. Vacío significa todos.
	Role Role
	// Sort es una clave de sortableColumns.
	Sort string
}

// sortableColumns es la lista blanca de ordenaciones admitidas.
//
// Esto no es comodidad, es seguridad. ORDER BY no admite parámetros: el nombre
// de la columna se concatena literalmente en el SQL. Pasar ahí un valor de la
// query string es inyección SQL directa, y ninguna librería te protege porque
// desde su punto de vista estás construyendo la consulta a propósito.
//
// Con un mapa, lo que llega del cliente es solo una CLAVE; el SQL sale de aquí,
// escrito por nosotros. Un valor desconocido no falla: cae en el orden por
// defecto.
//
// El prefijo "-" es el convenio habitual para descendente: ?sort=-created_at.
var sortableColumns = map[string]string{
	"created_at":  "created_at ASC",
	"-created_at": "created_at DESC",
	"name":        "name ASC",
	"-name":       "name DESC",
	"email":       "LOWER(email) ASC",
	"-email":      "LOWER(email) DESC",
}

const defaultSort = "created_at DESC"

// orderBy traduce la clave del cliente a SQL, o devuelve el orden por defecto.
func orderBy(sort string) string {
	if sql, ok := sortableColumns[sort]; ok {
		return sql
	}
	return defaultSort
}

// List devuelve una página de usuarios y el total que cumple el filtro.
//
// El total es el de TODOS los que cumplen el filtro, no los de esta página: es
// lo que el frontend necesita para pintar el paginador.
func (r *Repository) List(ctx context.Context, f Filter, p httpx.Pagination) ([]User, int64, error) {
	q := r.applyFilter(r.db.Session(ctx).Model(&User{}), f)

	// El Count va sobre la consulta CON filtros pero SIN paginación. Se hace
	// primero porque Limit/Offset alterarían el resultado.
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, database.Translate(err, resource)
	}

	// Si no hay nada que contar, nos ahorramos la segunda consulta.
	if total == 0 {
		return []User{}, 0, nil
	}

	var list []User
	err := q.
		Order(orderBy(f.Sort)).
		Limit(p.Limit()).
		Offset(p.Offset()).
		Find(&list).Error
	if err != nil {
		return nil, 0, database.Translate(err, resource)
	}

	return list, total, nil
}

// applyFilter añade las condiciones del filtro a la consulta.
//
// Está separado para que Count y Find usen exactamente las mismas, que es el
// bug clásico de los listados paginados: un total que no corresponde con lo que
// se muestra.
func (r *Repository) applyFilter(q *gorm.DB, f Filter) *gorm.DB {
	if s := strings.TrimSpace(f.Search); s != "" {
		patron := "%" + escapeLike(s) + "%"
		q = q.Where("name ILIKE ? OR email ILIKE ?", patron, patron)
	}

	if f.Role != "" {
		q = q.Where("role = ?", f.Role)
	}

	return q
}

// escapeLike neutraliza los comodines de LIKE dentro del texto buscado.
//
// En un patrón LIKE, % significa "cualquier cosa" y _ "un carácter cualquiera".
// Sin escapar, buscar "100%" devolvería todas las filas, y buscar "a_b"
// encontraría "axb". No es un agujero de seguridad —el valor sigue yendo
// parametrizado— pero sí un resultado incorrecto y desconcertante.
//
// La barra invertida escapa, así que hay que escaparla primero, o escaparía al
// carácter de escape que añadimos después.
func escapeLike(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, "%", `\%`)
	s = strings.ReplaceAll(s, "_", `\_`)
	return s
}

// Update guarda los cambios de un usuario ya existente.
//
// Select fija qué columnas se escriben. Sin él, GORM haría un UPDATE de todas,
// incluida password_hash: si el struct llegara con ese campo vacío por
// cualquier motivo, borraría la contraseña del usuario. Enumerar las columnas
// hace que un campo que no debe cambiar aquí no pueda cambiar por accidente.
func (r *Repository) Update(ctx context.Context, u *User) error {
	res := r.db.Session(ctx).
		Model(u).
		Select("name", "role", "updated_at").
		Updates(u)

	if res.Error != nil {
		return database.Translate(res.Error, resource)
	}

	// GORM no considera un error que el UPDATE no afecte a ninguna fila. Sin
	// esta comprobación, actualizar un usuario borrado por otra petición
	// devolvería 200 y el cliente creería que su cambio se guardó.
	if res.RowsAffected == 0 {
		return errs.NotFound(resource)
	}

	return nil
}

// Delete borra un usuario.
func (r *Repository) Delete(ctx context.Context, id uuid.UUID) error {
	res := r.db.Session(ctx).Delete(&User{}, "id = ?", id)

	if res.Error != nil {
		return database.Translate(res.Error, resource)
	}

	// Mismo caso que en Update: borrar algo que no existe debe ser un 404, no
	// un 204 que hace creer al cliente que había algo y lo eliminó.
	if res.RowsAffected == 0 {
		return errs.NotFound(resource)
	}

	return nil
}
