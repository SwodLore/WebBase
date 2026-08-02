package users

import (
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/SwodLore/web-base/core/password"
)

// Los DTO son los tipos que cruzan el cable. Están separados del modelo por dos
// razones que se notan enseguida:
//
//  1. Seguridad. Response no tiene PasswordHash, así que es imposible filtrarlo
//     por descuido. Con un solo struct habría que confiar en un `json:"-"` que
//     cualquiera puede borrar en un refactor sin que falle ningún test.
//
//  2. Independencia. El esquema de la base de datos y el contrato de la API
//     cambian por motivos distintos y a ritmos distintos. Con tipos separados,
//     partir una columna en dos no rompe a ningún cliente.

// CreateRequest es el cuerpo de POST /users.
type CreateRequest struct {
	Email    string `json:"email"    validate:"required,email,max=254"`
	Name     string `json:"name"     validate:"required,min=2,max=100"`
	Password string `json:"password" validate:"required,min=8,max=72"`

	// Role es opcional: si no llega, el usuario se crea como "user".
	// Sin omitempty, un rol vacío fallaría la regla oneof en vez de tomar el
	// valor por defecto.
	Role Role `json:"role" validate:"omitempty,oneof=user admin"`
}

// El máximo de la contraseña no es una cifra arbitraria: es el límite duro de
// bcrypt. Ver core/password.MaxLength.
var _ = password.MaxLength

// Normalize limpia los datos antes de que se validen.
//
// httpx.Decode lo llama solo, y lo llama ANTES de validar. Ese orden es lo que
// hace que un correo pegado con espacios —"  ana@ejemplo.com "— se acepte en
// lugar de rechazarse con un 422 que el usuario no entendería.
//
// La contraseña NO se toca: los espacios de una contraseña son parte de la
// contraseña, y recortarlos haría que la elegida al registrarse no coincidiera
// con la escrita al entrar.
func (r *CreateRequest) Normalize() {
	r.Email = strings.ToLower(strings.TrimSpace(r.Email))
	r.Name = strings.TrimSpace(r.Name)
	r.Role = Role(strings.TrimSpace(string(r.Role)))
}

// UpdateRequest es el cuerpo de PATCH /users/{id}.
//
// Los campos son punteros para poder distinguir tres situaciones que un string
// normal confunde en una sola:
//
//	{"name": "Ana"}   -> puntero no nulo    -> cambia el nombre
//	{"name": ""}      -> puntero a ""       -> lo deja vacío (y validate lo rechaza)
//	{}                -> puntero nil        -> no toca el nombre
//
// Sin punteros, los dos últimos casos son idénticos y un PATCH que solo quiere
// cambiar el rol borraría el nombre sin querer. Es la diferencia entre PATCH
// (cambio parcial) y PUT (reemplazo completo).
//
// El correo no se puede cambiar aquí a propósito: cambiar la dirección cambia
// la identidad con la que se inicia sesión, así que necesita verificar la
// dirección nueva antes de aplicarla. Eso es un flujo propio, no un campo más
// de un formulario de edición.
type UpdateRequest struct {
	Name *string `json:"name" validate:"omitempty,min=2,max=100"`
	Role *Role   `json:"role" validate:"omitempty,oneof=user admin"`
}

// Normalize recorta el nombre si vino.
//
// Solo si el puntero no es nil: tocarlo cuando es nil crearía un valor donde el
// cliente no envió ninguno, que es justo lo que los punteros evitan.
func (r *UpdateRequest) Normalize() {
	if r.Name != nil {
		*r.Name = strings.TrimSpace(*r.Name)
	}
	if r.Role != nil {
		*r.Role = Role(strings.TrimSpace(string(*r.Role)))
	}
}

// Response es un usuario tal y como lo ve el cliente.
//
// No tiene PasswordHash, y no puede tenerlo: no existe el campo.
type Response struct {
	ID        uuid.UUID `json:"id"`
	Email     string    `json:"email"`
	Name      string    `json:"name"`
	Role      Role      `json:"role"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// NewResponse convierte el modelo en su representación pública.
//
// Está exportada porque el módulo auth la necesita: el login devuelve los
// tokens junto con el usuario, y esa conversión debe ser la MISMA que usa este
// módulo. Si auth construyera su propio DTO de usuario, tendríamos dos sitios
// donde decidir qué campos son públicos, y tarde o temprano uno de los dos
// incluiría de más.
func NewResponse(u *User) Response {
	return Response{
		ID:        u.ID,
		Email:     u.Email,
		Name:      u.Name,
		Role:      u.Role,
		CreatedAt: u.CreatedAt,
		UpdatedAt: u.UpdatedAt,
	}
}

// newResponses convierte una lista.
//
// Devuelve un slice ya inicializado, nunca nil: httpx.Paginated también lo
// normaliza, pero es mejor que el tipo no produzca nils desde el principio.
func newResponses(list []User) []Response {
	out := make([]Response, 0, len(list))
	for i := range list {
		// &list[i] y no un `for _, u := range` con &u: aunque desde Go 1.22 la
		// variable del bucle es nueva en cada vuelta, tomar la dirección del
		// elemento real evita una copia por iteración.
		out = append(out, NewResponse(&list[i]))
	}
	return out
}
