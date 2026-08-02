package users

import (
	"context"
	"strings"

	"github.com/google/uuid"

	"github.com/SwodLore/web-base/core/errs"
	"github.com/SwodLore/web-base/core/httpx"
	"github.com/SwodLore/web-base/core/identity"
)

// Store es lo que el service necesita de la persistencia.
//
// Declarado aquí, en el consumidor, igual que health.Checker en la fase 3. Y
// se llama Store y no Repository por lo mismo que el interface de la biblioteca
// estándar se llama io.Reader y no FileInterface: el nombre describe el PAPEL
// que cumple, no quién lo implementa. *Repository lo satisface; mañana podría
// hacerlo un caché o un cliente de otro servicio, sin tocar esta línea.
//
// Tiene exactamente los métodos que el service usa. Ese recorte es lo que hace
// que el doble de pruebas de service_test.go quepa en una pantalla.
type Store interface {
	Create(ctx context.Context, u *User) error
	ByID(ctx context.Context, id uuid.UUID) (*User, error)
	ByEmail(ctx context.Context, email string) (*User, error)
	List(ctx context.Context, f Filter, p httpx.Pagination) ([]User, int64, error)
	Update(ctx context.Context, u *User) error
	Delete(ctx context.Context, id uuid.UUID) error
}

// Hasher cifra contraseñas.
//
// Otro interface del lado del consumidor, y aquí la razón es medible: bcrypt
// tarda unos 60 ms a propósito. Con la implementación real inyectada
// directamente, un test que cree veinte usuarios se va a más de un segundo solo
// cifrando. Con el interface, el test usa un doble instantáneo y comprueba lo
// que le importa, que es la lógica y no el algoritmo de hash.
type Hasher interface {
	Hash(plain string) (string, error)
}

// Service es la lógica de negocio de los usuarios.
//
// No sabe qué es HTTP —no ve un ResponseWriter ni un status— ni qué es SQL —no
// ve GORM ni una transacción—. Recibe y devuelve tipos del dominio. Esa
// ignorancia es lo que permite probarlo entero sin base de datos y reutilizarlo
// desde un comando de CLI o una tarea de fondo.
type Service struct {
	store  Store
	hasher Hasher
}

func NewService(store Store, hasher Hasher) *Service {
	return &Service{store: store, hasher: hasher}
}

// Create da de alta un usuario.
func (s *Service) Create(ctx context.Context, req CreateRequest) (*User, error) {
	// Normalizar antes de guardar. El índice único es sobre LOWER(email), así
	// que "Ana@X.com " y "ana@x.com" chocarían igualmente; recortar y pasar a
	// minúsculas evita además que el usuario vea su correo escrito de forma
	// distinta a como espera.
	email := strings.ToLower(strings.TrimSpace(req.Email))

	hash, err := s.hasher.Hash(req.Password)
	if err != nil {
		// Ya viene tipado desde core/password: un 422 si la contraseña excede
		// el límite de bcrypt, un 500 si falló otra cosa.
		return nil, err
	}

	role := req.Role
	if role == "" {
		// El valor por defecto se decide aquí y no en la base de datos porque
		// es una regla de negocio: "quien se da de alta empieza siendo un
		// usuario normal". El DEFAULT de la columna es la red de seguridad para
		// los caminos que no pasan por aquí.
		role = RoleUser
	}

	u := &User{
		Email:        email,
		Name:         strings.TrimSpace(req.Name),
		PasswordHash: hash,
		Role:         role,
	}

	if err := s.store.Create(ctx, u); err != nil {
		return nil, err
	}

	return u, nil
}

// ByID devuelve un usuario, o errs.NotFound.
//
// No comprueba permisos: la usan el módulo auth y los comandos internos, que no
// actúan en nombre de nadie. El endpoint HTTP usa ByIDFor.
func (s *Service) ByID(ctx context.Context, id uuid.UUID) (*User, error) {
	return s.store.ByID(ctx, id)
}

// ByEmail busca por correo. La usa el login de la fase 6.
func (s *Service) ByEmail(ctx context.Context, email string) (*User, error) {
	return s.store.ByEmail(ctx, email)
}

// ─── Autorización ─────────────────────────────────────────────────────────
//
// Estas reglas viven en el service y no en un middleware porque dependen de los
// DATOS —comparar el {id} de la URL con quien llama—, no de la ruta. Un
// middleware solo ve la petición; para saber si eres el dueño hace falta
// conocer el recurso.
//
// La identidad se lee del context, igual que el logger. La alternativa sería
// pasarla como parámetro en cada firma de la cadena de llamadas, que es
// exactamente lo que el context existe para evitar. A cambio hay que ser
// disciplinado: toda función que dependa de quién llama debe decirlo en su
// nombre o en su documentación, como estas dos.

// canAccess indica si quien llama puede ver o modificar al usuario indicado.
//
// Un administrador puede con cualquiera; el resto, solo consigo mismo.
func canAccess(ctx context.Context, targetID uuid.UUID) bool {
	caller, ok := identity.From(ctx)
	if !ok {
		return false
	}
	return caller.Role == RoleAdmin.String() || caller.UserID == targetID
}

// ByIDFor devuelve un usuario comprobando que quien llama pueda verlo.
func (s *Service) ByIDFor(ctx context.Context, id uuid.UUID) (*User, error) {
	if !canAccess(ctx, id) {
		// 403 y no 404.
		//
		// Devolver 404 ocultaría la existencia del usuario, que a veces se
		// prefiere. Aquí no aporta: los identificadores son UUID v7 y no se
		// pueden enumerar, así que quien pregunta por uno concreto ya lo
		// conocía. El 403 le dice la verdad —existe, no te dejo— en vez de
		// mandarle a buscar un recurso que sí está.
		return nil, errs.Forbidden("solo puedes consultar tu propio usuario")
	}
	return s.store.ByID(ctx, id)
}

// UpdateFor aplica un cambio parcial comprobando permisos.
func (s *Service) UpdateFor(ctx context.Context, id uuid.UUID, req UpdateRequest) (*User, error) {
	if !canAccess(ctx, id) {
		return nil, errs.Forbidden("solo puedes modificar tu propio usuario")
	}

	// El rol es la excepción: nadie se asciende a sí mismo.
	//
	// Sin esta comprobación, un usuario normal podría hacerse administrador con
	// un PATCH sobre su propia cuenta, porque canAccess ya le da permiso para
	// editarse. Es el agujero clásico de una autorización que se queda en "¿es
	// el dueño?" sin mirar QUÉ está cambiando.
	if req.Role != nil && !identity.HasRole(ctx, RoleAdmin.String()) {
		return nil, errs.Forbidden("solo un administrador puede cambiar el rol")
	}

	return s.Update(ctx, id, req)
}

// List devuelve una página de usuarios y el total que cumple el filtro.
func (s *Service) List(ctx context.Context, f Filter, p httpx.Pagination) ([]User, int64, error) {
	return s.store.List(ctx, f, p)
}

// Update aplica un cambio parcial.
//
// Lee, modifica y guarda, en vez de lanzar un UPDATE directo. Cuesta una
// consulta más y a cambio: distingue "no existe" (404) antes de tocar nada, y
// deja el objeto completo disponible para futuras reglas de negocio que
// necesiten el estado anterior.
func (s *Service) Update(ctx context.Context, id uuid.UUID, req UpdateRequest) (*User, error) {
	u, err := s.store.ByID(ctx, id)
	if err != nil {
		return nil, err
	}

	// Solo se toca lo que llegó. Un puntero nil significa "no lo menciones",
	// no "ponlo a vacío".
	if req.Name != nil {
		u.Name = strings.TrimSpace(*req.Name)
	}

	if req.Role != nil {
		if !req.Role.Valid() {
			// Defensa en profundidad: validate ya lo rechaza con oneof, pero
			// el service también se invoca desde tests y desde comandos de CLI,
			// donde no hay DTO que validar.
			return nil, errs.Validation(errs.Field{
				Field:   "role",
				Message: "debe ser uno de: user, admin",
			})
		}
		u.Role = *req.Role
	}

	if err := s.store.Update(ctx, u); err != nil {
		return nil, err
	}

	return u, nil
}

// Delete elimina un usuario, o devuelve errs.NotFound si no existe.
func (s *Service) Delete(ctx context.Context, id uuid.UUID) error {
	return s.store.Delete(ctx, id)
}

// Nota sobre transacciones: este service no usa database.Tx.
//
// No es un olvido. Una transacción solo hace falta cuando varias escrituras
// deben confirmarse o revertirse juntas, y aquí cada operación es una sola
// escritura. Envolver un único INSERT en una transacción no aporta atomicidad
// —ya la tiene— y solo añade ruido.
//
// La tentación clásica es usarla para "comprobar que el correo no existe y
// luego insertar". Tampoco vale: entre el SELECT y el INSERT cabe otra
// petición, y ninguna transacción en el nivel de aislamiento por defecto lo
// impide. Lo que lo impide es el índice único, y por eso el conflicto se
// detecta en Repository.Create traduciendo el error de Postgres.
//
// El primer uso legítimo de Tx llega en la fase 6: rotar un refresh token es
// revocar el viejo y crear el nuevo, y esas dos escrituras sí tienen que ser
// una sola.
