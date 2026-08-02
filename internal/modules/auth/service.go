package auth

import (
	"context"
	"log/slog"
	"time"

	"github.com/google/uuid"

	"github.com/SwodLore/web-base/core/errs"
	"github.com/SwodLore/web-base/core/logger"
	"github.com/SwodLore/web-base/core/token"
	"github.com/SwodLore/web-base/internal/modules/users"
)

// ─── Lo que el service necesita, declarado donde se usa ───────────────────

// TokenStore es la persistencia de los refresh tokens.
type TokenStore interface {
	Create(ctx context.Context, t *RefreshToken) error
	ByHash(ctx context.Context, hash string) (*RefreshToken, error)
	Revoke(ctx context.Context, id uuid.UUID, at time.Time) error
	RevokeAllForUser(ctx context.Context, userID uuid.UUID, at time.Time) (int64, error)
}

// UserService es lo que auth necesita del módulo de usuarios.
//
// Se reutiliza el service de users en vez de hablar con su repositorio: crear
// un usuario implica normalizar el correo, cifrar la contraseña y asignar el
// rol por defecto, y esas reglas ya viven ahí. Duplicarlas aquí garantizaría que
// dentro de seis meses las dos copias no coincidan.
type UserService interface {
	Create(ctx context.Context, req users.CreateRequest) (*users.User, error)
	ByEmail(ctx context.Context, email string) (*users.User, error)
	ByID(ctx context.Context, id uuid.UUID) (*users.User, error)
}

// PasswordVerifier comprueba una contraseña contra su hash.
type PasswordVerifier interface {
	Matches(hash, plain string) bool
	// Hash se usa para el trabajo en balde del login fallido. Ver Login.
	Hash(plain string) (string, error)
}

// AccessIssuer emite los tokens de acceso.
type AccessIssuer interface {
	Issue(userID uuid.UUID, role string) (string, time.Time, error)
}

// TxManager ejecuta varias escrituras como una sola unidad.
//
// Aquí sí hace falta, y es el primer sitio del proyecto donde es así: rotar un
// refresh token es revocar el viejo y crear el nuevo, y si lo segundo falla
// después de lo primero, el usuario se queda sin sesión sin haber hecho nada
// mal. *database.DB lo satisface.
type TxManager interface {
	Tx(ctx context.Context, fn func(ctx context.Context) error) error
}

// ─── Service ──────────────────────────────────────────────────────────────

// Service resuelve el registro, el login y la renovación de sesiones.
type Service struct {
	users      UserService
	tokens     TokenStore
	passwords  PasswordVerifier
	access     AccessIssuer
	tx         TxManager
	refreshTTL time.Duration
}

func NewService(
	usersSvc UserService,
	tokens TokenStore,
	passwords PasswordVerifier,
	access AccessIssuer,
	tx TxManager,
	refreshTTL time.Duration,
) *Service {
	return &Service{
		users:      usersSvc,
		tokens:     tokens,
		passwords:  passwords,
		access:     access,
		tx:         tx,
		refreshTTL: refreshTTL,
	}
}

// Register da de alta un usuario y le abre sesión.
func (s *Service) Register(ctx context.Context, req RegisterRequest) (*users.User, TokenPair, error) {
	// El rol se fija aquí, no llega del cliente. RegisterRequest ni siquiera
	// tiene ese campo, pero al construir el CreateRequest hay que ser explícito:
	// dejarlo vacío funcionaría igual —users.Service pone "user" por defecto—
	// pero entonces la seguridad de este endpoint dependería del valor por
	// defecto de otro paquete.
	u, err := s.users.Create(ctx, users.CreateRequest{
		Email:    req.Email,
		Name:     req.Name,
		Password: req.Password,
		Role:     users.RoleUser,
	})
	if err != nil {
		// Llega ya tipado: 409 si el correo existe, 422 si algo no valida.
		return nil, TokenPair{}, err
	}

	pair, err := s.issuePair(ctx, u)
	if err != nil {
		return nil, TokenPair{}, err
	}

	return u, pair, nil
}

// errInvalidCredentials es la ÚNICA respuesta a un login fallido.
//
// El mismo error para "ese correo no existe" y para "la contraseña no es esa".
// Distinguirlos convierte el login en un detector de cuentas: probando correos
// se averigua quién está registrado, que es información valiosa por sí sola y
// el primer paso de un ataque dirigido.
func errInvalidCredentials() error {
	return errs.Unauthorized("correo o contraseña incorrectos").
		WithCode("invalid_credentials")
}

// Login comprueba las credenciales y abre sesión.
func (s *Service) Login(ctx context.Context, req LoginRequest) (*users.User, TokenPair, error) {
	u, err := s.users.ByEmail(ctx, req.Email)
	if err != nil {
		if errs.IsKind(err, errs.KindNotFound) {
			// Trabajo en balde a propósito.
			//
			// Sin esto, un correo inexistente responde en microsegundos y uno
			// real tarda los ~60 ms de bcrypt. Esa diferencia es medible desde
			// fuera, así que el mensaje genérico no serviría de nada: el reloj
			// delataría igualmente qué cuentas existen.
			//
			// Cifrando algo aquí, ambos caminos tardan lo mismo.
			_, _ = s.passwords.Hash(req.Password)
			return nil, TokenPair{}, errInvalidCredentials()
		}
		return nil, TokenPair{}, err
	}

	if !s.passwords.Matches(u.PasswordHash, req.Password) {
		return nil, TokenPair{}, errInvalidCredentials()
	}

	pair, err := s.issuePair(ctx, u)
	if err != nil {
		return nil, TokenPair{}, err
	}

	return u, pair, nil
}

// Refresh canjea un refresh token por un par nuevo.
//
// La rotación es el punto: cada refresco invalida el token usado y entrega otro.
// Así, un token robado sirve una sola vez, y en cuanto el dueño legítimo intenta
// usar el suyo se descubre el robo (ver reuseDetected).
//
// Todo ocurre dentro de una transacción: revocar el viejo y crear el nuevo son
// una sola operación o no son nada. Sin ella, un fallo entre ambas dejaría al
// usuario sin sesión sin haber hecho nada.
func (s *Service) Refresh(ctx context.Context, raw string) (*users.User, TokenPair, error) {
	var (
		u     *users.User
		pair  TokenPair
		reuso *RefreshToken
	)

	err := s.inTx(ctx, func(ctx context.Context) error {
		now := time.Now()

		stored, err := s.tokens.ByHash(ctx, token.HashOpaque(raw))
		if err != nil {
			if errs.IsKind(err, errs.KindNotFound) {
				// Un token que no existe: inventado, o de una sesión ya
				// limpiada. No hay nada más que hacer.
				return errInvalidSession()
			}
			return err
		}

		if stored.Revoked() {
			// Alguien está usando un token YA GASTADO.
			//
			// Aquí SOLO se anota. La revocación masiva no puede hacerse dentro
			// de la transacción: esta función va a devolver un error, la
			// transacción hará ROLLBACK, y ese rollback desharía exactamente la
			// medida de seguridad que acabábamos de tomar. Se ejecuta después,
			// ya fuera.
			reuso = stored
			return errInvalidSession()
		}

		if stored.Expired(now) {
			return errInvalidSession()
		}

		u, err = s.users.ByID(ctx, stored.UserID)
		if err != nil {
			// El usuario se borró mientras su sesión seguía viva.
			if errs.IsKind(err, errs.KindNotFound) {
				return errInvalidSession()
			}
			return err
		}

		if err := s.tokens.Revoke(ctx, stored.ID, now); err != nil {
			return err
		}

		pair, err = s.issuePair(ctx, u)
		return err
	})

	// Fuera de la transacción abortada, donde las escrituras sí persisten.
	if reuso != nil {
		s.reuseDetected(ctx, reuso, time.Now())
		return nil, TokenPair{}, errInvalidSession()
	}

	if err != nil {
		return nil, TokenPair{}, err
	}

	return u, pair, nil
}

// Logout revoca el refresh token indicado.
//
// No falla si el token no existe o ya estaba revocado. Cerrar sesión debe
// funcionar siempre: un error aquí dejaría al usuario en una pantalla que dice
// que sigue dentro cuando ya no lo está, y además convertiría este endpoint en
// otra forma de comprobar si un token es válido.
func (s *Service) Logout(ctx context.Context, raw string) error {
	stored, err := s.tokens.ByHash(ctx, token.HashOpaque(raw))
	if err != nil {
		if errs.IsKind(err, errs.KindNotFound) {
			return nil
		}
		return err
	}

	return s.tokens.Revoke(ctx, stored.ID, time.Now())
}

// LogoutAll cierra todas las sesiones de un usuario.
func (s *Service) LogoutAll(ctx context.Context, userID uuid.UUID) error {
	n, err := s.tokens.RevokeAllForUser(ctx, userID, time.Now())
	if err != nil {
		return err
	}

	logger.From(ctx).Info("sesiones cerradas",
		slog.String("user_id", userID.String()),
		slog.Int64("sesiones", n),
	)
	return nil
}

// Me devuelve el usuario de la sesión actual.
func (s *Service) Me(ctx context.Context, userID uuid.UUID) (*users.User, error) {
	return s.users.ByID(ctx, userID)
}

// ─── Internos ─────────────────────────────────────────────────────────────

// errInvalidSession es la respuesta genérica a cualquier problema con un
// refresh token, por el mismo motivo que errInvalidCredentials.
func errInvalidSession() error {
	return errs.Unauthorized("la sesión no es válida, vuelve a iniciar sesión").
		WithCode("invalid_session")
}

// reuseDetected reacciona a la reutilización de un token ya revocado.
//
// Si el usuario legítimo ya rotó ese token, el que acaba de llegar es una copia
// robada. Y si fue el ladrón quien rotó primero, el que llega ahora es el del
// dueño. No hay forma de distinguirlos, así que se cierran TODAS las sesiones
// de ese usuario: quien tenga la contraseña podrá volver a entrar, y el ladrón
// no la tiene.
//
// DEBE llamarse fuera de la transacción de Refresh. Dentro, el rollback que
// provoca el error devuelto al cliente desharía estas revocaciones.
//
// No devuelve error a propósito: quien llama va a responder con
// errInvalidSession pase lo que pase, y un fallo al revocar no debe convertirse
// en un 500 que además le confirme al atacante que algo distinto ocurrió. Se
// registra y se sigue.
func (s *Service) reuseDetected(ctx context.Context, stored *RefreshToken, now time.Time) {
	log := logger.From(ctx)

	n, err := s.tokens.RevokeAllForUser(ctx, stored.UserID, now)
	if err != nil {
		log.Error("no se pudieron cerrar las sesiones tras detectar reutilización",
			slog.String("user_id", stored.UserID.String()),
			slog.Any("error", err),
		)
		return
	}

	// Al nivel WARN y no INFO: es una anomalía que alguien debería mirar. Si se
	// repite para el mismo usuario, hay un problema real.
	log.Warn("refresh token reutilizado; se cierran todas las sesiones",
		slog.String("user_id", stored.UserID.String()),
		slog.String("token_id", stored.ID.String()),
		slog.Int64("sesiones_cerradas", n),
	)
}

// issuePair emite un access token y un refresh token nuevos.
func (s *Service) issuePair(ctx context.Context, u *users.User) (TokenPair, error) {
	access, expiresAt, err := s.access.Issue(u.ID, u.Role.String())
	if err != nil {
		return TokenPair{}, err
	}

	raw, hash, err := token.NewOpaque()
	if err != nil {
		return TokenPair{}, err
	}

	err = s.tokens.Create(ctx, &RefreshToken{
		UserID:    u.ID,
		TokenHash: hash,
		ExpiresAt: time.Now().Add(s.refreshTTL),
	})
	if err != nil {
		return TokenPair{}, err
	}

	// raw solo existe en esta variable y en la respuesta al cliente. En la base
	// de datos quedó únicamente su hash.
	return newTokenPair(access, raw, expiresAt), nil
}

// inTx ejecuta fn dentro de una transacción, o directamente si no hay gestor.
//
// Permitir un TxManager nil hace que los tests unitarios del service no
// necesiten uno; en producción el container siempre lo inyecta.
func (s *Service) inTx(ctx context.Context, fn func(context.Context) error) error {
	if s.tx == nil {
		return fn(ctx)
	}
	return s.tx.Tx(ctx, fn)
}
