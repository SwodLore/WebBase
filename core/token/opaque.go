package token

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"fmt"

	"github.com/SwodLore/web-base/core/errs"
)

// opaqueBytes es la entropía de un refresh token: 256 bits.
//
// "Opaco" significa que el token no dice nada: es ruido aleatorio, no lleva
// datos dentro y solo sirve para buscarlo en la base de datos. Es justo lo
// contrario de un JWT, y es lo correcto aquí: un refresh token vive durante
// días, así que lo que interesa es poder revocarlo, no que se pueda validar sin
// consultar nada.
//
// 256 bits hacen que adivinar uno sea inviable: ni con toda la capacidad de
// cómputo del planeta durante la vida del universo.
const opaqueBytes = 32

// NewOpaque genera un refresh token y su hash.
//
// Devuelve dos valores porque van a sitios distintos, y esa separación es el
// punto entero:
//
//	raw   -> se envía al cliente. El servidor no vuelve a verlo jamás.
//	hash  -> se guarda en la base de datos.
//
// Así, quien consiga una copia de la base de datos no obtiene sesiones
// utilizables: tendría que invertir SHA-256, que no se puede.
func NewOpaque() (raw, hash string, err error) {
	buf := make([]byte, opaqueBytes)

	// crypto/rand, no math/rand. math/rand es predecible: conociendo unos
	// pocos valores se deduce la secuencia entera, y con ella todos los tokens
	// que vas a emitir.
	if _, err := rand.Read(buf); err != nil {
		return "", "", errs.Internal(fmt.Errorf("token: generando aleatoriedad: %w", err))
	}

	// URLEncoding sin relleno: el token viaja en JSON y a veces en URLs, así
	// que conviene que no lleve +, / ni =.
	raw = base64.RawURLEncoding.EncodeToString(buf)

	return raw, HashOpaque(raw), nil
}

// HashOpaque calcula el hash con el que se busca un token en la base de datos.
//
// SHA-256 y no bcrypt, y la razón no es la pereza:
//
//   - bcrypt es lento a propósito para frenar la fuerza bruta sobre contraseñas
//     que las personas eligen mal. Aquí el secreto son 256 bits aleatorios: no
//     hay nada que adivinar, así que la lentitud no aporta seguridad y sí
//     castiga cada refresco.
//   - bcrypt usa una sal distinta en cada hash, de modo que el mismo token
//     produce hashes distintos. No se puede indexar ni buscar por igualdad, que
//     es exactamente lo que hace falta.
func HashOpaque(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// EqualHash compara dos hashes en tiempo constante.
//
// La búsqueda normal va por índice, así que esta función es para los casos en
// que se comparan dos hashes en memoria. Se usa subtle.ConstantTimeCompare y no
// == porque la comparación de cadenas de Go se detiene en el primer byte
// distinto: midiendo el tiempo, un atacante podría ir descubriendo el valor
// correcto byte a byte.
func EqualHash(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}
