// Package token emite y verifica los tokens de acceso y de refresco.
package token

import (
	"errors"
	"fmt"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"

	"github.com/SwodLore/web-base/core/errs"
)

// MinSecretLength es el mínimo admitido para la clave de firma.
//
// HMAC-SHA256 produce una firma de 256 bits, así que una clave más corta que
// eso reduce la seguridad real por debajo de lo que el algoritmo promete. Y una
// clave corta se puede atacar por fuerza bruta sin conexión: el atacante ya
// tiene el token firmado, así que puede probar claves a la velocidad de su
// hardware, sin pasar por tu servidor ni por tu rate limiting.
const MinSecretLength = 32

// Claims es lo que un token de acceso afirma sobre quien lo presenta.
type Claims struct {
	UserID    uuid.UUID
	Role      string
	IssuedAt  time.Time
	ExpiresAt time.Time
}

// jwtClaims es la representación serializada. RegisteredClaims aporta los
// campos estándar (sub, exp, iat, iss, jti); Role es nuestro añadido.
type jwtClaims struct {
	Role string `json:"role"`
	jwt.RegisteredClaims
}

// JWT emite y verifica tokens de acceso.
type JWT struct {
	secret []byte
	issuer string
	ttl    time.Duration
}

// NewJWT construye el emisor.
//
// Falla si la clave es demasiado corta. Fallar al arrancar es incómodo; que la
// autenticación de producción se pueda falsificar lo es mucho más.
func NewJWT(secret, issuer string, ttl time.Duration) (*JWT, error) {
	if len(secret) < MinSecretLength {
		return nil, fmt.Errorf(
			"token: la clave de firma debe tener al menos %d caracteres (tiene %d)",
			MinSecretLength, len(secret),
		)
	}
	if issuer == "" {
		return nil, errors.New("token: falta el emisor (issuer)")
	}
	if ttl <= 0 {
		return nil, errors.New("token: la duración debe ser positiva")
	}

	return &JWT{secret: []byte(secret), issuer: issuer, ttl: ttl}, nil
}

// TTL es la duración de los tokens que emite.
func (j *JWT) TTL() time.Duration { return j.ttl }

// Issue firma un token de acceso para un usuario.
//
// Devuelve también la fecha de caducidad para que el cliente sepa cuándo
// refrescar sin tener que decodificar el token.
func (j *JWT) Issue(userID uuid.UUID, role string) (string, time.Time, error) {
	now := time.Now()
	expiresAt := now.Add(j.ttl)

	claims := jwtClaims{
		Role: role,
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   userID.String(),
			Issuer:    j.issuer,
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(expiresAt),
			// El jti identifica este token en concreto. Hoy no se usa; es lo
			// que permitiría una lista de revocación si algún día hace falta
			// invalidar un access token antes de que caduque.
			ID: uuid.New().String(),
		},
	}

	signed, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(j.secret)
	if err != nil {
		return "", time.Time{}, errs.Internal(fmt.Errorf("token: firmando: %w", err))
	}

	return signed, expiresAt, nil
}

// Verify comprueba un token y devuelve lo que afirma.
//
// Cualquier fallo sale como 401 con un mensaje deliberadamente vago: al cliente
// no le sirve de nada saber si el token caducó, si la firma no cuadra o si el
// emisor es otro, y a un atacante que está sondeando sí le serviría.
func (j *JWT) Verify(raw string) (Claims, error) {
	var claims jwtClaims

	_, err := jwt.ParseWithClaims(raw, &claims,
		func(t *jwt.Token) (any, error) { return j.secret, nil },

		// Esta línea es la más importante del paquete.
		//
		// Sin WithValidMethods, la librería acepta el algoritmo que venga
		// escrito en la cabecera del token, y eso lo elige el atacante. Los dos
		// ataques clásicos:
		//
		//   alg: none  -> "este token no lleva firma, acéptalo tal cual".
		//   alg: RS256 -> si el servidor firmara con RSA, el atacante manda un
		//                 token HS256 firmado con la clave PÚBLICA, y el
		//                 servidor la usa como clave secreta para verificar.
		//
		// Fijar la lista de algoritmos admitidos cierra ambos de una vez.
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),

		// Rechaza tokens emitidos por otro sistema que comparta la clave.
		jwt.WithIssuer(j.issuer),

		// Un token sin exp nunca caducaría. Exigirlo evita que un cambio en el
		// emisor produzca tokens eternos sin que nadie lo note.
		jwt.WithExpirationRequired(),
	)
	if err != nil {
		return Claims{}, unauthorized(err)
	}

	userID, err := uuid.Parse(claims.Subject)
	if err != nil {
		return Claims{}, errs.Unauthorized("token inválido").Wrap(err)
	}

	if claims.ExpiresAt == nil {
		return Claims{}, errs.Unauthorized("token inválido")
	}

	return Claims{
		UserID:    userID,
		Role:      claims.Role,
		IssuedAt:  claims.IssuedAt.Time,
		ExpiresAt: claims.ExpiresAt.Time,
	}, nil
}

// unauthorized traduce los errores de la librería.
//
// La caducidad se distingue de los demás casos con un código propio —no con un
// mensaje distinto— porque el cliente necesita saber que debe refrescar en vez
// de mandar al usuario a la pantalla de login. Es información que su propio
// token ya contiene, así que no revela nada nuevo.
func unauthorized(err error) error {
	if errors.Is(err, jwt.ErrTokenExpired) {
		return errs.Unauthorized("el token ha caducado").WithCode("token_expired").Wrap(err)
	}
	return errs.Unauthorized("token inválido").Wrap(err)
}
