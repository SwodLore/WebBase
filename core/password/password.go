// Package password cifra y verifica contraseñas.
//
// Existe ya en la fase 5, antes que el módulo de autenticación, porque la tabla
// users tiene password_hash NOT NULL: no se puede crear un usuario sin decidir
// cómo se guarda su contraseña. La fase 6 construye el login encima.
package password

import (
	"errors"
	"fmt"

	"golang.org/x/crypto/bcrypt"

	"github.com/SwodLore/web-base/core/errs"
)

// MaxLength es el límite duro de bcrypt: 72 bytes.
//
// No es una recomendación, es cómo funciona el algoritmo. Durante años las
// implementaciones truncaban en silencio, de modo que dos contraseñas que
// compartían los primeros 72 bytes abrían la misma cuenta. Las versiones
// actuales de x/crypto devuelven error en lugar de truncar, y aquí lo
// convertimos en un error de validación para que el usuario se entere.
//
// Ojo: son BYTES, no caracteres. Una contraseña con acentos o emoji agota el
// límite antes de lo que parece.
const MaxLength = 72

// Bcrypt cifra contraseñas con bcrypt.
//
// Es un struct y no funciones sueltas para poder ajustar el coste: los tests lo
// bajan al mínimo. Con el coste por defecto, cada hash tarda unos 60 ms —que es
// justo el objetivo— y un test que cree veinte usuarios se iría a más de un
// segundo solo cifrando.
type Bcrypt struct {
	// Cost es el factor de trabajo. Si es 0 se usa bcrypt.DefaultCost (10).
	//
	// Cada punto DUPLICA el tiempo de cálculo. Ese es el propósito: encarecer
	// la fuerza bruta. Conviene revisarlo cada pocos años, porque el hardware
	// del atacante mejora y el tuyo también.
	Cost int
}

// Hash cifra una contraseña en claro.
func (b Bcrypt) Hash(plain string) (string, error) {
	cost := b.Cost
	if cost == 0 {
		cost = bcrypt.DefaultCost
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(plain), cost)
	if err != nil {
		// Es culpa del dato de entrada, no del servidor: merece un 422 y no
		// un 500.
		if errors.Is(err, bcrypt.ErrPasswordTooLong) {
			return "", errs.Validation(errs.Field{
				Field:   "password",
				Message: fmt.Sprintf("no puede superar los %d bytes", MaxLength),
			}).Wrap(err)
		}
		return "", errs.Internal(err)
	}

	// bcrypt guarda la sal dentro del propio hash, así que no hay que
	// almacenarla en otra columna: el resultado ya contiene algoritmo, coste,
	// sal y digest.
	return string(hash), nil
}

// Compare verifica una contraseña contra su hash.
//
// Devuelve nil si coincide. bcrypt compara en tiempo constante, así que no
// filtra información por cuánto tarda.
func (b Bcrypt) Compare(hash, plain string) error {
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(plain))
}

// Matches indica si la contraseña corresponde al hash.
func (b Bcrypt) Matches(hash, plain string) bool {
	return b.Compare(hash, plain) == nil
}
