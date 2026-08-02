package database

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"

	"github.com/SwodLore/web-base/core/errs"
)

// Códigos de error de PostgreSQL. La lista completa está en la documentación
// oficial, apéndice A; estos son los que un repositorio se encuentra de verdad.
const (
	pgUniqueViolation      = "23505"
	pgForeignKeyViolation  = "23503"
	pgNotNullViolation     = "23502"
	pgCheckViolation       = "23514"
	pgStringTooLong        = "22001"
	pgInvalidTextRepr      = "22P02" // p. ej. un UUID mal formado
	pgSerializationFailure = "40001"
	pgDeadlockDetected     = "40P01"
	pgQueryCanceled        = "57014"
)

// Translate convierte un error de la capa de persistencia en un error de dominio.
//
// Es la frontera entre GORM y el resto de la aplicación. Un repositorio termina
// siempre con `return database.Translate(err, "usuario")`, y a partir de ahí
// nadie más sabe que existe GORM: el service recibe un errs.NotFound y el
// handler lo convierte en un 404 sin tocar nada específico de la base de datos.
//
// resource es el nombre en singular de lo que se buscaba, para el mensaje del
// 404: "usuario no encontrado".
func Translate(err error, resource string) error {
	if err == nil {
		return nil
	}

	// Si ya es un error de dominio, respétalo. Ocurre cuando un repositorio
	// valida algo por su cuenta antes de tocar la base de datos.
	var domain *errs.Error
	if errors.As(err, &domain) {
		return domain
	}

	if errors.Is(err, gorm.ErrRecordNotFound) {
		return errs.NotFound(resource)
	}

	// El context cancelado no es un fallo del servidor: casi siempre significa
	// que el cliente cerró la conexión y ya no hay nadie esperando la respuesta.
	// Registrarlo como error interno llena el log de falsos positivos.
	if errors.Is(err, context.Canceled) {
		return errs.BadRequest("la petición fue cancelada").Wrap(err)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return errs.Internal(err).WithCode("database_timeout")
	}

	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return translatePgError(pgErr, err)
	}

	// Cualquier otra cosa es un fallo nuestro: el mensaje real se queda en el
	// log, el cliente recibe un 500 genérico.
	return errs.Internal(err)
}

func translatePgError(pgErr *pgconn.PgError, original error) error {
	switch pgErr.Code {
	case pgUniqueViolation:
		// El mensaje es genérico a propósito. Decir "el correo a@b.com ya está
		// registrado" convierte el formulario de registro en un detector de
		// cuentas: cualquiera puede comprobar si alguien tiene cuenta aquí.
		//
		// Si para un caso concreto necesitas ser específico, usa
		// IsUniqueViolation en el repositorio y construye tú el mensaje.
		return errs.Conflict("ya existe un registro con esos datos").Wrap(original)

	case pgForeignKeyViolation:
		// Puede significar dos cosas opuestas: que apuntas a algo que no existe,
		// o que intentas borrar algo a lo que otros apuntan. El 409 vale para
		// ambas: el estado actual no admite la operación.
		return errs.Conflict("la operación choca con datos relacionados").Wrap(original)

	case pgNotNullViolation:
		// Un campo obligatorio llegó vacío. Debería haberlo cazado la validación
		// de core/validate; si llega hasta aquí, falta una regla en el DTO.
		return errs.Validation(errs.Field{
			Field:   pgErr.ColumnName,
			Message: "es obligatorio",
		}).Wrap(original)

	case pgStringTooLong:
		return errs.Validation(errs.Field{
			Field:   pgErr.ColumnName,
			Message: "el valor es demasiado largo",
		}).Wrap(original)

	case pgCheckViolation:
		return errs.Validation(errs.Field{
			Field:   pgErr.ColumnName,
			Message: "el valor no es válido",
		}).Wrap(original)

	case pgInvalidTextRepr:
		// Típicamente un UUID mal formado en la URL. Es culpa del cliente.
		return errs.BadRequest("uno de los valores tiene un formato inválido").Wrap(original)

	case pgSerializationFailure, pgDeadlockDetected:
		// Colisión entre transacciones concurrentes. Postgres aborta una para
		// romper el empate; reintentar suele funcionar. 409 le dice al cliente
		// que puede volver a intentarlo, cosa que un 500 no comunica.
		return errs.Conflict("conflicto de concurrencia, inténtalo de nuevo").Wrap(original)

	case pgQueryCanceled:
		return errs.Internal(original).WithCode("database_timeout")

	default:
		return errs.Internal(original)
	}
}

// IsUniqueViolation indica si el error viene de un índice único.
//
// Sirve para que un repositorio pueda dar un mensaje mejor que el genérico:
//
//	if database.IsUniqueViolation(err) && database.ConstraintName(err) == "users_email_key" {
//	    return errs.Conflict("ese correo ya está registrado").Wrap(err)
//	}
func IsUniqueViolation(err error) bool {
	return pgCode(err) == pgUniqueViolation
}

// IsForeignKeyViolation indica si el error viene de una clave foránea.
func IsForeignKeyViolation(err error) bool {
	return pgCode(err) == pgForeignKeyViolation
}

// IsNotFound indica si la consulta no devolvió filas.
func IsNotFound(err error) bool {
	return errors.Is(err, gorm.ErrRecordNotFound)
}

// ConstraintName devuelve el nombre de la restricción que se violó, o "".
//
// Es el nombre del índice o de la constraint en la base de datos, así que
// acoplarse a él acopla el código al esquema: si renombras el índice en una
// migración, esta comparación deja de funcionar en silencio. Úsalo solo cuando
// el mensaje concreto valga ese precio.
func ConstraintName(err error) string {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.ConstraintName
	}
	return ""
}

func pgCode(err error) string {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code
	}
	return ""
}
