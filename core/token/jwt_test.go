package token_test

import (
	"net/http"
	"strings"
	"testing"
	"time"

	jwtlib "github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SwodLore/web-base/core/errs"
	"github.com/SwodLore/web-base/core/token"
)

const claveDePruebas = "una-clave-de-al-menos-32-caracteres!"

func emisor(t *testing.T) *token.JWT {
	t.Helper()
	j, err := token.NewJWT(claveDePruebas, "test", time.Hour)
	require.NoError(t, err)
	return j
}

func TestNewJWTRechazaClavesDebiles(t *testing.T) {
	casos := []struct {
		nombre string
		clave  string
		issuer string
		ttl    time.Duration
	}{
		{"clave vacía", "", "test", time.Hour},
		{"clave corta", "demasiado-corta", "test", time.Hour},
		{"justo por debajo del mínimo", strings.Repeat("x", token.MinSecretLength-1), "test", time.Hour},
		{"sin emisor", claveDePruebas, "", time.Hour},
		{"duración cero", claveDePruebas, "test", 0},
	}

	for _, c := range casos {
		t.Run(c.nombre, func(t *testing.T) {
			_, err := token.NewJWT(c.clave, c.issuer, c.ttl)
			assert.Error(t, err, "debería negarse a arrancar")
		})
	}
}

func TestEmitirYVerificar(t *testing.T) {
	j := emisor(t)
	id := uuid.New()

	raw, expiresAt, err := j.Issue(id, "admin")
	require.NoError(t, err)
	assert.NotEmpty(t, raw)
	assert.WithinDuration(t, time.Now().Add(time.Hour), expiresAt, 5*time.Second)

	claims, err := j.Verify(raw)
	require.NoError(t, err)
	assert.Equal(t, id, claims.UserID)
	assert.Equal(t, "admin", claims.Role)
}

// Cada token lleva su propio jti, así que dos tokens del mismo usuario emitidos
// a la vez son distintos y se podrían revocar por separado.
func TestCadaTokenEsUnico(t *testing.T) {
	j := emisor(t)
	id := uuid.New()

	uno, _, err := j.Issue(id, "user")
	require.NoError(t, err)
	dos, _, err := j.Issue(id, "user")
	require.NoError(t, err)

	assert.NotEqual(t, uno, dos)
}

func TestVerifyRechazaOtraClave(t *testing.T) {
	j := emisor(t)
	atacante, err := token.NewJWT("otra-clave-de-al-menos-32-caracteres", "test", time.Hour)
	require.NoError(t, err)

	falso, _, err := atacante.Issue(uuid.New(), "admin")
	require.NoError(t, err)

	_, err = j.Verify(falso)

	require.Error(t, err)
	assert.Equal(t, http.StatusUnauthorized, errs.From(err).Kind.Status())
}

func TestVerifyRechazaOtroEmisor(t *testing.T) {
	j := emisor(t)
	// Misma clave, distinto issuer: simula otro sistema del mismo grupo que
	// comparte el secreto.
	otro, err := token.NewJWT(claveDePruebas, "otro-sistema", time.Hour)
	require.NoError(t, err)

	ajeno, _, err := otro.Issue(uuid.New(), "admin")
	require.NoError(t, err)

	_, err = j.Verify(ajeno)
	assert.Error(t, err)
}

func TestVerifyRechazaTokenCaducado(t *testing.T) {
	j, err := token.NewJWT(claveDePruebas, "test", time.Nanosecond)
	require.NoError(t, err)

	raw, _, err := j.Issue(uuid.New(), "user")
	require.NoError(t, err)

	time.Sleep(2 * time.Millisecond)
	_, err = j.Verify(raw)

	require.Error(t, err)
	e := errs.From(err)
	assert.Equal(t, http.StatusUnauthorized, e.Kind.Status())
	// Código propio: el cliente debe refrescar, no volver al login.
	assert.Equal(t, "token_expired", e.Code)
}

// El ataque clásico: el atacante cambia la cabecera a alg:none y quita la
// firma. Si la librería aceptara el algoritmo que viene en el token, colaría.
func TestVerifyRechazaAlgNone(t *testing.T) {
	claims := jwtlib.MapClaims{
		"sub":  uuid.New().String(),
		"role": "admin",
		"iss":  "test",
		"exp":  time.Now().Add(time.Hour).Unix(),
	}

	sinFirma, err := jwtlib.NewWithClaims(jwtlib.SigningMethodNone, claims).
		SignedString(jwtlib.UnsafeAllowNoneSignatureType)
	require.NoError(t, err)

	_, err = emisor(t).Verify(sinFirma)

	require.Error(t, err, "WithValidMethods debería rechazarlo")
	assert.Equal(t, http.StatusUnauthorized, errs.From(err).Kind.Status())
}

func TestVerifyRechazaBasura(t *testing.T) {
	j := emisor(t)

	for _, entrada := range []string{"", "no-es-un-jwt", "a.b.c", "Bearer algo"} {
		t.Run(entrada, func(t *testing.T) {
			_, err := j.Verify(entrada)
			assert.Error(t, err)
		})
	}
}

// Un token manipulado byte a byte debe fallar la verificación de firma.
func TestVerifyDetectaManipulacion(t *testing.T) {
	j := emisor(t)

	raw, _, err := j.Issue(uuid.New(), "user")
	require.NoError(t, err)

	partes := strings.Split(raw, ".")
	require.Len(t, partes, 3)
	// Alteramos el payload, dejando la firma original.
	manipulado := partes[0] + "." + partes[1] + "x." + partes[2]

	_, err = j.Verify(manipulado)
	assert.Error(t, err)
}

// El error del cliente nunca debe explicar POR QUÉ falló más allá de lo
// imprescindible.
func TestVerifyNoFiltraDetalles(t *testing.T) {
	j := emisor(t)

	_, err := j.Verify("a.b.c")

	e := errs.From(err)
	assert.Equal(t, "token inválido", e.Message)
	assert.NotContains(t, e.Message, "signature")
}
