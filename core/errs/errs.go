// Package errs define los errores de dominio de la aplicación y su traducción
// a HTTP.
//
// Es el equivalente a los exception filters de NestJS. La idea es que un
// service pueda devolver errs.NotFound("usuario") sin saber nada de HTTP, y que
// exista un único lugar —httpx.Error— que decida que eso significa un 404 con
// cierto cuerpo JSON. Si mañana esta lógica se expone también por gRPC, el
// service no cambia.
package errs

import (
	"errors"
	"fmt"
	"net/http"
)

// Kind es la categoría del error. Es lo que determina el status HTTP.
//
// Son pocas y cerradas a propósito: si cada feature inventa su propia
// categoría, volvemos a tener la traducción a HTTP repartida por todas partes.
type Kind uint8

const (
	// KindInternal es el cero valor a propósito: un Error construido sin
	// especificar categoría es un fallo del servidor, que es la suposición
	// segura. Equivocarse hacia el 500 es preferible a devolver un 200 con un
	// error dentro.
	KindInternal Kind = iota
	KindBadRequest
	KindValidation
	KindUnauthorized
	KindForbidden
	KindNotFound
	KindMethodNotAllowed
	KindConflict
	KindPayloadTooLarge
	KindTooManyRequests
)

// Status traduce la categoría al código HTTP correspondiente.
func (k Kind) Status() int {
	switch k {
	case KindBadRequest:
		return http.StatusBadRequest
	case KindValidation:
		// 422 y no 400: el JSON se entendió perfectamente, lo que falla es que
		// su contenido no cumple las reglas de negocio. La distinción le sirve
		// al frontend para saber si puede pintar errores por campo.
		return http.StatusUnprocessableEntity
	case KindUnauthorized:
		// 401 significa "no sé quién eres" (falta el token o no es válido).
		return http.StatusUnauthorized
	case KindForbidden:
		// 403 significa "sé quién eres y no te dejo". Confundirlos hace que el
		// frontend mande a la pantalla de login a quien ya inició sesión.
		return http.StatusForbidden
	case KindNotFound:
		return http.StatusNotFound
	case KindMethodNotAllowed:
		return http.StatusMethodNotAllowed
	case KindConflict:
		return http.StatusConflict
	case KindPayloadTooLarge:
		return http.StatusRequestEntityTooLarge
	case KindTooManyRequests:
		return http.StatusTooManyRequests
	default:
		return http.StatusInternalServerError
	}
}

// defaultCode es el código estable que se envía al cliente cuando no se indica
// uno más específico.
func (k Kind) defaultCode() string {
	switch k {
	case KindBadRequest:
		return "bad_request"
	case KindValidation:
		return "validation_error"
	case KindUnauthorized:
		return "unauthorized"
	case KindForbidden:
		return "forbidden"
	case KindNotFound:
		return "not_found"
	case KindMethodNotAllowed:
		return "method_not_allowed"
	case KindConflict:
		return "conflict"
	case KindPayloadTooLarge:
		return "payload_too_large"
	case KindTooManyRequests:
		return "too_many_requests"
	default:
		return "internal_error"
	}
}

// Field es un error asociado a un campo concreto de la petición.
type Field struct {
	Field   string `json:"field"`
	Message string `json:"message"`
}

// Error es un error de dominio.
//
// Separa deliberadamente dos cosas que suelen mezclarse:
//
//   - Message y Fields son PÚBLICOS: viajan al cliente.
//   - cause es PRIVADO: se registra en el log y no sale nunca de aquí.
//
// Esa frontera es de seguridad, no de estilo. Un "connection refused
// 10.0.3.14:5432" en la respuesta le regala a un atacante la topología de tu
// red; el mismo texto en el log te dice qué arreglar.
type Error struct {
	Kind Kind

	// Code es un identificador estable y legible por máquina, pensado para que
	// el frontend haga switch sobre él. A diferencia de Message, no debe
	// cambiar aunque se reescriba el texto.
	Code string

	// Message es el texto legible por una persona.
	Message string

	// Fields detalla los errores por campo. Solo lo rellena la validación.
	Fields []Field

	// cause es el error original. Nunca se serializa.
	cause error
}

// Error implementa el interface error.
func (e *Error) Error() string {
	if e.cause != nil {
		return e.Message + ": " + e.cause.Error()
	}
	return e.Message
}

// Unwrap expone la causa a errors.Is y errors.As.
//
// Sin esto, envolver un error rompería la cadena: errors.Is(err, sql.ErrNoRows)
// devolvería false aunque esa fuera exactamente la causa.
func (e *Error) Unwrap() error { return e.cause }

// Cause devuelve el error original, o nil. Solo para registrarlo en el log.
func (e *Error) Cause() error { return e.cause }

// WithCode sustituye el código genérico por uno específico del dominio.
//
//	errs.NotFound("usuario").WithCode("user_not_found")
func (e *Error) WithCode(code string) *Error {
	e.Code = code
	return e
}

// Wrap adjunta el error original, para que quede en el log sin llegar al cliente.
//
//	errs.Conflict("el correo ya está registrado").Wrap(err)
func (e *Error) Wrap(cause error) *Error {
	e.cause = cause
	return e
}

// new construye un Error con el código por defecto de su categoría.
func newError(kind Kind, format string, args ...any) *Error {
	return &Error{
		Kind:    kind,
		Code:    kind.defaultCode(),
		Message: fmt.Sprintf(format, args...),
	}
}

// BadRequest: la petición está mal formada (JSON inválido, parámetro ilegible).
func BadRequest(format string, args ...any) *Error {
	return newError(KindBadRequest, format, args...)
}

// Validation: la petición se entendió, pero su contenido no cumple las reglas.
func Validation(fields ...Field) *Error {
	e := newError(KindValidation, "la petición contiene campos inválidos")
	e.Fields = fields
	return e
}

// Unauthorized: no hay credenciales, o no son válidas.
func Unauthorized(format string, args ...any) *Error {
	return newError(KindUnauthorized, format, args...)
}

// Forbidden: hay credenciales válidas, pero no bastan para esta operación.
func Forbidden(format string, args ...any) *Error {
	return newError(KindForbidden, format, args...)
}

// NotFound: el recurso no existe.
//
// Recibe el nombre del recurso y no un mensaje completo para que todos los 404
// de la API se lean igual, sin que cada quien redacte el suyo.
func NotFound(resource string) *Error {
	return newError(KindNotFound, "%s no encontrado", resource)
}

// MethodNotAllowed: la ruta existe, pero no acepta ese verbo HTTP.
func MethodNotAllowed(method string) *Error {
	return newError(KindMethodNotAllowed, "el método %s no está permitido en esta ruta", method)
}

// Conflict: la operación choca con el estado actual (un correo ya registrado,
// una escritura concurrente).
func Conflict(format string, args ...any) *Error {
	return newError(KindConflict, format, args...)
}

// PayloadTooLarge: el cuerpo de la petición supera el límite permitido.
func PayloadTooLarge(format string, args ...any) *Error {
	return newError(KindPayloadTooLarge, format, args...)
}

// TooManyRequests: el cliente superó su cuota.
func TooManyRequests(format string, args ...any) *Error {
	return newError(KindTooManyRequests, format, args...)
}

// Internal: un fallo del servidor.
//
// El mensaje público es siempre el mismo y siempre inofensivo; el error real
// viaja en cause, rumbo al log.
func Internal(cause error) *Error {
	e := newError(KindInternal, "error interno del servidor")
	e.cause = cause
	return e
}

// From convierte cualquier error en un *Error.
//
// Esta función es la red de seguridad de toda la API. Si el error ya es de
// dominio, lo devuelve tal cual. Si no lo es —un error de GORM, de la red, de
// una librería de terceros— se convierte en un 500 genérico con el original
// guardado como causa.
//
// Es lo que garantiza que ningún mensaje de error inesperado se filtre a un
// cliente por olvido: hay que declarar explícitamente que algo es público.
func From(err error) *Error {
	if err == nil {
		return nil
	}

	var e *Error
	if errors.As(err, &e) {
		return e
	}

	return Internal(err)
}

// IsKind indica si err, o alguno de los errores que envuelve, es de esa categoría.
//
//	if errs.IsKind(err, errs.KindNotFound) { … }
func IsKind(err error, kind Kind) bool {
	var e *Error
	return errors.As(err, &e) && e.Kind == kind
}
