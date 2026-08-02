package users_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SwodLore/web-base/core/errs"
	"github.com/SwodLore/web-base/core/httpx"
	"github.com/SwodLore/web-base/internal/modules/users"
)

// ─── Dobles de prueba ─────────────────────────────────────────────────────
//
// Estos tests no tocan Postgres: comprueban DECISIONES, no persistencia.
// "¿normaliza el correo antes de guardarlo?", "¿asigna el rol por defecto?",
// "¿un PATCH sin campos deja el usuario intacto?". Nada de eso necesita una
// base de datos, y meterla haría los tests más lentos y más frágiles.
//
// Lo que sí necesita Postgres —que el índice único funcione, que el orden sea
// el correcto— está en repository_test.go.

// storeFalso implementa users.Store guardando en un mapa.
type storeFalso struct {
	usuarios map[uuid.UUID]*users.User

	// Permite forzar un fallo en la operación que se quiera probar.
	errCreate error
	errByID   error

	// Registra lo último que se le pidió guardar, para poder afirmar sobre ello.
	ultimoCreado *users.User
}

func nuevoStore() *storeFalso {
	return &storeFalso{usuarios: map[uuid.UUID]*users.User{}}
}

func (s *storeFalso) Create(_ context.Context, u *users.User) error {
	if s.errCreate != nil {
		return s.errCreate
	}
	if u.ID == uuid.Nil {
		u.ID = uuid.New() // en producción lo hace el hook BeforeCreate
	}
	s.usuarios[u.ID] = u
	s.ultimoCreado = u
	return nil
}

func (s *storeFalso) ByID(_ context.Context, id uuid.UUID) (*users.User, error) {
	if s.errByID != nil {
		return nil, s.errByID
	}
	u, ok := s.usuarios[id]
	if !ok {
		return nil, errs.NotFound("usuario")
	}
	return u, nil
}

func (s *storeFalso) ByEmail(_ context.Context, email string) (*users.User, error) {
	for _, u := range s.usuarios {
		if strings.EqualFold(u.Email, email) {
			return u, nil
		}
	}
	return nil, errs.NotFound("usuario")
}

func (s *storeFalso) List(_ context.Context, _ users.Filter, _ httpx.Pagination) ([]users.User, int64, error) {
	out := make([]users.User, 0, len(s.usuarios))
	for _, u := range s.usuarios {
		out = append(out, *u)
	}
	return out, int64(len(out)), nil
}

func (s *storeFalso) Update(_ context.Context, u *users.User) error {
	if _, ok := s.usuarios[u.ID]; !ok {
		return errs.NotFound("usuario")
	}
	s.usuarios[u.ID] = u
	return nil
}

func (s *storeFalso) Delete(_ context.Context, id uuid.UUID) error {
	if _, ok := s.usuarios[id]; !ok {
		return errs.NotFound("usuario")
	}
	delete(s.usuarios, id)
	return nil
}

// hasherFalso evita pagar los ~60 ms de bcrypt en cada test.
//
// Usa sha256 y no algo como "hash("+plain+")" porque un doble que incrusta el
// texto en claro haría pasar por bueno un código que sí lo filtra. El doble
// debe cumplir el contrato que se está probando, no solo devolver algo distinto.
type hasherFalso struct{ err error }

func (h hasherFalso) Hash(plain string) (string, error) {
	if h.err != nil {
		return "", h.err
	}
	suma := sha256.Sum256([]byte(plain))
	return "sha256:" + hex.EncodeToString(suma[:]), nil
}

func nuevoService() (*users.Service, *storeFalso) {
	store := nuevoStore()
	return users.NewService(store, hasherFalso{}), store
}

func peticionValida() users.CreateRequest {
	return users.CreateRequest{
		Email:    "ana@ejemplo.com",
		Name:     "Ana",
		Password: "contraseña-larga",
	}
}

// ─── Create ───────────────────────────────────────────────────────────────

func TestCreateNormalizaElCorreo(t *testing.T) {
	svc, _ := nuevoService()

	req := peticionValida()
	req.Email = "  Ana@EJEMPLO.com  "

	u, err := svc.Create(context.Background(), req)

	require.NoError(t, err)
	// Sin normalizar, el índice sobre LOWER(email) seguiría impidiendo el
	// duplicado, pero el usuario vería su correo con mayúsculas y espacios.
	assert.Equal(t, "ana@ejemplo.com", u.Email)
}

func TestCreateRecortaElNombre(t *testing.T) {
	svc, _ := nuevoService()

	req := peticionValida()
	req.Name = "  Ana  "

	u, err := svc.Create(context.Background(), req)

	require.NoError(t, err)
	assert.Equal(t, "Ana", u.Name)
}

func TestCreateAsignaElRolPorDefecto(t *testing.T) {
	svc, _ := nuevoService()

	u, err := svc.Create(context.Background(), peticionValida())

	require.NoError(t, err)
	assert.Equal(t, users.RoleUser, u.Role, "quien se da de alta empieza como usuario normal")
}

func TestCreateRespetaElRolIndicado(t *testing.T) {
	svc, _ := nuevoService()

	req := peticionValida()
	req.Role = users.RoleAdmin

	u, err := svc.Create(context.Background(), req)

	require.NoError(t, err)
	assert.Equal(t, users.RoleAdmin, u.Role)
}

// El test que garantiza que la contraseña nunca se guarda en claro.
func TestCreateNuncaGuardaLaContraseñaEnClaro(t *testing.T) {
	svc, store := nuevoService()

	req := peticionValida()
	req.Password = "mi-contraseña-secreta"

	_, err := svc.Create(context.Background(), req)
	require.NoError(t, err)

	assert.NotContains(t, store.ultimoCreado.PasswordHash, "mi-contraseña-secreta")
	assert.NotEmpty(t, store.ultimoCreado.PasswordHash)
}

func TestCreatePropagaElErrorDelHasher(t *testing.T) {
	store := nuevoStore()
	fallo := errs.Validation(errs.Field{Field: "password", Message: "demasiado larga"})
	svc := users.NewService(store, hasherFalso{err: fallo})

	_, err := svc.Create(context.Background(), peticionValida())

	require.Error(t, err)
	assert.Equal(t, http.StatusUnprocessableEntity, errs.From(err).Kind.Status())
	assert.Nil(t, store.ultimoCreado, "no debería haber intentado guardar nada")
}

func TestCreatePropagaElConflictoDelStore(t *testing.T) {
	store := nuevoStore()
	store.errCreate = errs.Conflict("ese correo ya está registrado").WithCode("email_taken")
	svc := users.NewService(store, hasherFalso{})

	_, err := svc.Create(context.Background(), peticionValida())

	require.Error(t, err)
	e := errs.From(err)
	assert.Equal(t, http.StatusConflict, e.Kind.Status())
	assert.Equal(t, "email_taken", e.Code, "el código específico debe llegar intacto al handler")
}

// ─── Update ───────────────────────────────────────────────────────────────

func crearUsuario(t *testing.T, svc *users.Service) *users.User {
	t.Helper()
	u, err := svc.Create(context.Background(), peticionValida())
	require.NoError(t, err)
	return u
}

// El caso que justifica los punteros en UpdateRequest: un PATCH que solo toca
// el rol no debe borrar el nombre.
func TestUpdateSoloTocaLosCamposEnviados(t *testing.T) {
	svc, _ := nuevoService()
	u := crearUsuario(t, svc)

	rol := users.RoleAdmin
	actualizado, err := svc.Update(context.Background(), u.ID, users.UpdateRequest{Role: &rol})

	require.NoError(t, err)
	assert.Equal(t, users.RoleAdmin, actualizado.Role)
	assert.Equal(t, "Ana", actualizado.Name, "el nombre no debería haberse tocado")
}

func TestUpdateSinCamposNoCambiaNada(t *testing.T) {
	svc, _ := nuevoService()
	u := crearUsuario(t, svc)

	actualizado, err := svc.Update(context.Background(), u.ID, users.UpdateRequest{})

	require.NoError(t, err)
	assert.Equal(t, u.Name, actualizado.Name)
	assert.Equal(t, u.Role, actualizado.Role)
}

func TestUpdateRecortaElNombre(t *testing.T) {
	svc, _ := nuevoService()
	u := crearUsuario(t, svc)

	nombre := "  Ana María  "
	actualizado, err := svc.Update(context.Background(), u.ID, users.UpdateRequest{Name: &nombre})

	require.NoError(t, err)
	assert.Equal(t, "Ana María", actualizado.Name)
}

func TestUpdateRechazaUnRolInvalido(t *testing.T) {
	svc, _ := nuevoService()
	u := crearUsuario(t, svc)

	rol := users.Role("superadmin")
	_, err := svc.Update(context.Background(), u.ID, users.UpdateRequest{Role: &rol})

	require.Error(t, err)
	assert.Equal(t, http.StatusUnprocessableEntity, errs.From(err).Kind.Status())
}

func TestUpdateDeUnUsuarioInexistente(t *testing.T) {
	svc, _ := nuevoService()

	_, err := svc.Update(context.Background(), uuid.New(), users.UpdateRequest{})

	assert.Equal(t, http.StatusNotFound, errs.From(err).Kind.Status())
}

// ─── ByID y Delete ────────────────────────────────────────────────────────

func TestByIDDevuelveNotFound(t *testing.T) {
	svc, _ := nuevoService()

	_, err := svc.ByID(context.Background(), uuid.New())

	assert.Equal(t, http.StatusNotFound, errs.From(err).Kind.Status())
}

func TestDelete(t *testing.T) {
	svc, _ := nuevoService()
	u := crearUsuario(t, svc)

	require.NoError(t, svc.Delete(context.Background(), u.ID))

	_, err := svc.ByID(context.Background(), u.ID)
	assert.Equal(t, http.StatusNotFound, errs.From(err).Kind.Status())
}

func TestDeleteDeUnUsuarioInexistente(t *testing.T) {
	svc, _ := nuevoService()

	err := svc.Delete(context.Background(), uuid.New())

	assert.Equal(t, http.StatusNotFound, errs.From(err).Kind.Status())
}

// Un error inesperado del almacenamiento no debe convertirse en un 200 ni
// perder su categoría por el camino.
func TestErroresInesperadosSalenComo500(t *testing.T) {
	store := nuevoStore()
	store.errByID = errors.New("la conexión se cayó")
	svc := users.NewService(store, hasherFalso{})

	_, err := svc.ByID(context.Background(), uuid.New())

	assert.Equal(t, http.StatusInternalServerError, errs.From(err).Kind.Status())
}
