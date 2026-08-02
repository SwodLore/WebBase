// Package auth resuelve el registro, el inicio de sesión y la renovación de
// sesiones.
package auth

import (
	"time"

	"github.com/google/uuid"

	"github.com/SwodLore/web-base/core/database"
)

// RefreshToken es una sesión de larga duración.
//
// No guarda el token, sino su hash: el valor en claro solo lo tiene el cliente.
type RefreshToken struct {
	database.Base

	UserID    uuid.UUID
	TokenHash string
	ExpiresAt time.Time

	// RevokedAt es nil mientras el token sirve. Es un puntero y no un
	// time.Time porque el cero valor de time.Time ("1 de enero del año 1") es
	// una fecha real, y confundir "nunca revocado" con "revocado hace dos mil
	// años" sería un fallo de seguridad silencioso.
	RevokedAt *time.Time
}

func (RefreshToken) TableName() string { return "refresh_tokens" }

// Usable indica si el token sirve para renovar la sesión.
//
// Recibe el instante en lugar de llamar a time.Now() por dentro: una función
// que consulta el reloj no se puede probar sin esperar de verdad.
func (t *RefreshToken) Usable(now time.Time) bool {
	return !t.Revoked() && !t.Expired(now)
}

// Revoked indica si el token fue anulado.
func (t *RefreshToken) Revoked() bool { return t.RevokedAt != nil }

// Expired indica si el token ha caducado.
func (t *RefreshToken) Expired(now time.Time) bool { return now.After(t.ExpiresAt) }
