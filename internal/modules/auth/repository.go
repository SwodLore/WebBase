package auth

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/SwodLore/web-base/core/database"
)

var _ TokenStore = (*Repository)(nil)

// Repository guarda y recupera refresh tokens.
type Repository struct {
	db *database.DB
}

func NewRepository(db *database.DB) *Repository {
	return &Repository{db: db}
}

const resource = "sesión"

// Create guarda un refresh token nuevo.
func (r *Repository) Create(ctx context.Context, t *RefreshToken) error {
	return database.Translate(r.db.Session(ctx).Create(t).Error, resource)
}

// ByHash busca un token por su hash.
//
// Se busca por hash y no por el token en claro porque en la base de datos solo
// existe el hash. El índice único refresh_tokens_hash_key hace que esto sea una
// búsqueda directa, no un recorrido.
func (r *Repository) ByHash(ctx context.Context, hash string) (*RefreshToken, error) {
	var t RefreshToken
	err := r.db.Session(ctx).Where("token_hash = ?", hash).First(&t).Error
	if err != nil {
		return nil, database.Translate(err, resource)
	}
	return &t, nil
}

// Revoke anula un token concreto.
//
// El WHERE incluye "revoked_at IS NULL" para que la operación sea idempotente y
// para conservar la fecha de la PRIMERA revocación. Si dos peticiones
// simultáneas rotan el mismo token, la segunda no pisa la marca de la primera y
// RowsAffected le dice que llegó tarde.
func (r *Repository) Revoke(ctx context.Context, id uuid.UUID, at time.Time) error {
	res := r.db.Session(ctx).
		Model(&RefreshToken{}).
		Where("id = ? AND revoked_at IS NULL", id).
		Updates(map[string]any{"revoked_at": at, "updated_at": at})

	return database.Translate(res.Error, resource)
}

// RevokeAllForUser anula todas las sesiones vivas de un usuario.
//
// Se usa al cerrar sesión en todos los dispositivos y, sobre todo, cuando se
// detecta que alguien ha reutilizado un token ya gastado: en ese caso no
// sabemos cuál de las dos partes es la legítima, así que se cierran todas y se
// obliga a volver a iniciar sesión.
//
// Devuelve cuántas sesiones cerró, para poder registrarlo.
func (r *Repository) RevokeAllForUser(ctx context.Context, userID uuid.UUID, at time.Time) (int64, error) {
	res := r.db.Session(ctx).
		Model(&RefreshToken{}).
		Where("user_id = ? AND revoked_at IS NULL", userID).
		Updates(map[string]any{"revoked_at": at, "updated_at": at})

	if res.Error != nil {
		return 0, database.Translate(res.Error, resource)
	}
	return res.RowsAffected, nil
}

// DeleteExpired borra los tokens caducados hace más de un tiempo.
//
// No se borran nada más caducar: conservarlos un tiempo es lo que permite
// distinguir "este token nunca existió" de "este token existió y ya no vale",
// que es la señal que delata un robo.
//
// Es para una tarea periódica; hoy no lo llama nadie.
func (r *Repository) DeleteExpired(ctx context.Context, before time.Time) (int64, error) {
	res := r.db.Session(ctx).
		Where("expires_at < ?", before).
		Delete(&RefreshToken{})

	if res.Error != nil {
		return 0, database.Translate(res.Error, resource)
	}
	return res.RowsAffected, nil
}
