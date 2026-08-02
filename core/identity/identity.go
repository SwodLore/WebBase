// Package identity transporta quién hace una petición.
//
// Está separado del módulo de autenticación a propósito: quien EMITE la
// identidad es el módulo auth, pero quien la CONSUME es cualquier handler o
// service de la aplicación. Si viviera dentro de auth, todo el proyecto
// dependería del módulo de autenticación para saber quién llama.
package identity

import (
	"context"

	"github.com/google/uuid"
)

// Identity es quien hace la petición.
//
// Solo lleva lo que la autorización necesita: el identificador y el rol. No
// lleva el correo, ni el nombre, ni el usuario entero. Cuanto más pequeño sea
// este struct, menos se depende de que el token esté al día: si el nombre
// viajara aquí dentro, cambiarlo no surtiría efecto hasta que caducara el
// token.
type Identity struct {
	UserID uuid.UUID
	Role   string
}

// IsZero indica si la identidad está vacía.
func (i Identity) IsZero() bool {
	return i.UserID == uuid.Nil
}

// ctxKey es privada, igual que en core/logger: nadie de fuera puede colisionar
// con ella ni, más importante aquí, INYECTAR una identidad falsa en el context.
// Solo este paquete puede escribir en esa clave.
type ctxKey struct{}

// Into devuelve un context que lleva la identidad dentro.
//
// La llama el middleware de autenticación después de verificar el token.
func Into(ctx context.Context, i Identity) context.Context {
	return context.WithValue(ctx, ctxKey{}, i)
}

// From recupera la identidad del context.
//
// El booleano NO es opcional de facto: distinguir "no hay nadie autenticado" de
// "hay alguien con el UUID cero" es la diferencia entre negar el acceso y
// concedérselo a un fantasma. Ignorarlo es cómo se escriben los agujeros de
// autorización.
func From(ctx context.Context) (Identity, bool) {
	i, ok := ctx.Value(ctxKey{}).(Identity)
	if !ok || i.IsZero() {
		return Identity{}, false
	}
	return i, true
}

// UserID devuelve el identificador de quien llama, o uuid.Nil.
//
// Atajo para cuando ya sabes que la ruta está autenticada. Si el valor puede
// influir en una decisión de permisos, usa From y comprueba el booleano.
func UserID(ctx context.Context) uuid.UUID {
	i, _ := From(ctx)
	return i.UserID
}

// HasRole indica si quien llama tiene alguno de los roles indicados.
func HasRole(ctx context.Context, roles ...string) bool {
	i, ok := From(ctx)
	if !ok {
		return false
	}
	for _, r := range roles {
		if i.Role == r {
			return true
		}
	}
	return false
}
