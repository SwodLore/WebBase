// Package validate valida structs a partir de sus tags y traduce el resultado
// a errores de dominio.
//
// Es el equivalente al ValidationPipe de NestJS. La diferencia es que aquí la
// validación no se declara con decoradores sino con tags de struct, que Go lee
// por reflexión una sola vez y cachea.
package validate

import (
	"fmt"
	"reflect"
	"strings"

	"github.com/go-playground/validator/v10"

	"github.com/SwodLore/web-base/core/errs"
)

// v es único para todo el proceso a propósito: el validador cachea la
// información de reflexión de cada struct que ve. Crear uno por petición
// tiraría esa caché y pagaría la reflexión una y otra vez.
//
// Es seguro para uso concurrente.
var v = newValidator()

func newValidator() *validator.Validate {
	val := validator.New(validator.WithRequiredStructEnabled())

	// Sin esto, el error de un campo llamado EmailAddress se reportaría como
	// "EmailAddress", que es el nombre en Go. El cliente envió "email_address"
	// —el nombre del tag json— y es ese el que tiene que ver de vuelta, o no
	// podrá asociar el error a su campo del formulario.
	val.RegisterTagNameFunc(func(fld reflect.StructField) string {
		name := strings.SplitN(fld.Tag.Get("json"), ",", 2)[0]
		switch name {
		case "-":
			return ""
		case "":
			return fld.Name
		default:
			return name
		}
	})

	return val
}

// Struct valida s y devuelve un *errs.Error de categoría KindValidation si
// algún campo incumple sus reglas.
//
// Devuelve nil si s no es un struct: Decode se usa también con tipos que no
// tienen nada que validar (un []Item, un map), y eso no es un error.
func Struct(s any) error {
	if !isStruct(s) {
		return nil
	}

	err := v.Struct(s)
	if err == nil {
		return nil
	}

	// InvalidValidationError significa que el programa llamó mal a la
	// librería (un nil, un tipo imposible), no que los datos sean inválidos.
	// Es un bug nuestro, no del cliente: 500, no 422.
	var invalid *validator.InvalidValidationError
	if ok := asInvalid(err, &invalid); ok {
		return errs.Internal(err)
	}

	var verrs validator.ValidationErrors
	if !asValidationErrors(err, &verrs) {
		return errs.Internal(err)
	}

	fields := make([]errs.Field, 0, len(verrs))
	for _, fe := range verrs {
		fields = append(fields, errs.Field{
			Field:   fe.Field(),
			Message: message(fe),
		})
	}

	return errs.Validation(fields...)
}

// message traduce una regla incumplida a algo que una persona pueda leer.
//
// La librería solo nos dice el nombre de la regla ("min") y su parámetro
// ("8"); el texto lo ponemos nosotros. Añadir una regla nueva a un DTO sin
// añadirla aquí produce un mensaje genérico, no un fallo.
func message(fe validator.FieldError) string {
	switch fe.Tag() {
	case "required":
		return "es obligatorio"
	case "email":
		return "debe ser un correo electrónico válido"
	case "url":
		return "debe ser una URL válida"
	case "uuid", "uuid4":
		return "debe ser un UUID válido"
	case "min":
		if fe.Kind() == reflect.String {
			return fmt.Sprintf("debe tener al menos %s caracteres", fe.Param())
		}
		return fmt.Sprintf("debe ser como mínimo %s", fe.Param())
	case "max":
		if fe.Kind() == reflect.String {
			return fmt.Sprintf("no puede superar los %s caracteres", fe.Param())
		}
		return fmt.Sprintf("debe ser como máximo %s", fe.Param())
	case "len":
		return fmt.Sprintf("debe tener exactamente %s caracteres", fe.Param())
	case "gt":
		return fmt.Sprintf("debe ser mayor que %s", fe.Param())
	case "gte":
		return fmt.Sprintf("debe ser mayor o igual que %s", fe.Param())
	case "lt":
		return fmt.Sprintf("debe ser menor que %s", fe.Param())
	case "lte":
		return fmt.Sprintf("debe ser menor o igual que %s", fe.Param())
	case "oneof":
		return fmt.Sprintf("debe ser uno de: %s", strings.ReplaceAll(fe.Param(), " ", ", "))
	case "eqfield":
		return fmt.Sprintf("debe coincidir con %s", fe.Param())
	case "alphanum":
		return "solo admite letras y números"
	default:
		return fmt.Sprintf("no cumple la regla %q", fe.Tag())
	}
}

func isStruct(s any) bool {
	if s == nil {
		return false
	}
	t := reflect.TypeOf(s)
	for t.Kind() == reflect.Ptr {
		t = t.Elem()
	}
	return t.Kind() == reflect.Struct
}

// Estos dos envoltorios existen solo para que Struct se lea de corrido.
func asInvalid(err error, target **validator.InvalidValidationError) bool {
	e, ok := err.(*validator.InvalidValidationError)
	if ok {
		*target = e
	}
	return ok
}

func asValidationErrors(err error, target *validator.ValidationErrors) bool {
	e, ok := err.(validator.ValidationErrors)
	if ok {
		*target = e
	}
	return ok
}
