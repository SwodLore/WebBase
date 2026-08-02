// Package users es el módulo de referencia de esta base.
//
// Su estructura —model, dto, repository, service, handler, module— es la que
// copia el generador de la fase 9, así que vale la pena leerlo entero antes de
// escribir tu primer módulo.
//
// Las cuatro capas y la regla de cada una:
//
//	handler     traduce HTTP ↔ dominio. No decide nada.
//	service     la lógica de negocio. No sabe qué es HTTP ni qué es SQL.
//	repository  traduce dominio ↔ base de datos. No decide nada.
//	model/dto   los datos, separados según crucen o no el cable.
package users

import (
	"github.com/SwodLore/web-base/core/database"
)

// Role es el rol de un usuario.
//
// Es un tipo propio y no un string suelto para que el compilador distinga un
// rol de cualquier otra cadena. Con `string`, pasar un email donde va un rol
// compila perfectamente.
type Role string

const (
	RoleUser  Role = "user"
	RoleAdmin Role = "admin"
)

// Valid indica si el rol es uno de los admitidos.
//
// La misma lista está en la constraint users_role_valid de la migración 000001.
// La duplicación es deliberada: aquí sirve para dar un 422 con un mensaje útil,
// y allí para que ningún camino —una importación, un script, una consulta a
// mano— pueda meter un rol inválido. La validación de la aplicación mejora el
// mensaje; la de la base de datos es la que de verdad garantiza el dato.
func (r Role) Valid() bool {
	return r == RoleUser || r == RoleAdmin
}

func (r Role) String() string { return string(r) }

// User es un usuario tal y como vive en la base de datos.
//
// Fíjate en que NO tiene tags `json`. Es a propósito: este struct no debe
// serializarse nunca hacia el cliente, para eso está Response en dto.go. Si le
// pusiéramos tags, funcionaría —y ese es el problema: bastaría un
// httpx.OK(w, user) despistado para publicar el hash de la contraseña. Sin
// tags, ese descuido sigue siendo posible, pero el struct declara su intención.
type User struct {
	database.Base

	Email        string
	PasswordHash string
	Name         string
	Role         Role
}

// TableName fija el nombre de la tabla.
//
// GORM lo deduciría bien (User -> "users"), pero decirlo explícitamente evita
// que renombrar el struct renombre la tabla sin que nadie lo note.
func (User) TableName() string { return "users" }
