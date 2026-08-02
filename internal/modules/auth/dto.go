package auth

import (
	"strings"
	"time"

	"github.com/SwodLore/web-base/internal/modules/users"
)

// RegisterRequest es el cuerpo de POST /auth/register.
//
// Fíjate en lo que NO tiene: rol.
//
// Es la decisión de seguridad más importante de este archivo. Si el rol fuera
// un campo del formulario, cualquiera podría registrarse como administrador
// mandando {"role":"admin"}. Y no bastaría con "ignorarlo en el service": el
// campo tiene que no existir, para que DisallowUnknownFields lo rechace y quede
// constancia del intento.
//
// Los administradores se crean por otra vía: un admin ya existente usando
// POST /users, o una migración de datos inicial.
type RegisterRequest struct {
	Email    string `json:"email"    validate:"required,email,max=254"`
	Name     string `json:"name"     validate:"required,min=2,max=100"`
	Password string `json:"password" validate:"required,min=8,max=72"`
}

func (r *RegisterRequest) Normalize() {
	r.Email = strings.ToLower(strings.TrimSpace(r.Email))
	r.Name = strings.TrimSpace(r.Name)
}

// LoginRequest es el cuerpo de POST /auth/login.
//
// La contraseña solo se valida como obligatoria, sin longitud mínima. Aplicar
// aquí la regla de 8 caracteres tendría un efecto perverso: un 422 distinto del
// 401 le confirmaría al atacante que su intento ni siquiera llegó a comprobarse,
// y le ahorraría trabajo. Al validar el login, todo fallo debe parecerse.
type LoginRequest struct {
	Email    string `json:"email"    validate:"required,email"`
	Password string `json:"password" validate:"required"`
}

func (r *LoginRequest) Normalize() {
	r.Email = strings.ToLower(strings.TrimSpace(r.Email))
}

// RefreshRequest es el cuerpo de POST /auth/refresh y de POST /auth/logout.
type RefreshRequest struct {
	RefreshToken string `json:"refresh_token" validate:"required"`
}

// TokenPair es lo que devuelven el registro, el login y la renovación.
type TokenPair struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`

	// TokenType siempre es "Bearer". Va explícito porque es lo que el cliente
	// tiene que escribir en la cabecera Authorization, y decírselo evita que lo
	// adivine.
	TokenType string `json:"token_type"`

	// ExpiresIn son los segundos que le quedan al access token.
	//
	// En segundos y no como fecha a propósito: una fecha absoluta obliga al
	// cliente a tener la hora bien puesta, y los relojes de los móviles se
	// desvían. Una duración relativa funciona con el reloj que sea.
	ExpiresIn int `json:"expires_in"`
}

func newTokenPair(access, refresh string, expiresAt time.Time) TokenPair {
	return TokenPair{
		AccessToken:  access,
		RefreshToken: refresh,
		TokenType:    "Bearer",
		ExpiresIn:    int(time.Until(expiresAt).Seconds()),
	}
}

// AuthResponse es la respuesta del registro y del login: los tokens y quién
// eres, para que el cliente no tenga que pedir su perfil justo después.
type AuthResponse struct {
	TokenPair
	User users.Response `json:"user"`
}
