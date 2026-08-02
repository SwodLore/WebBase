package token_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SwodLore/web-base/core/token"
)

func TestNewOpaqueGeneraTokensDistintos(t *testing.T) {
	vistos := make(map[string]bool, 1000)

	for range 1000 {
		raw, hash, err := token.NewOpaque()
		require.NoError(t, err)
		require.NotEmpty(t, raw)
		require.NotEmpty(t, hash)

		assert.False(t, vistos[raw], "dos tokens no pueden repetirse")
		vistos[raw] = true
	}
}

// El hash es lo único que llega a la base de datos, así que no debe permitir
// reconstruir el token.
func TestElHashNoContieneElToken(t *testing.T) {
	raw, hash, err := token.NewOpaque()
	require.NoError(t, err)

	assert.NotEqual(t, raw, hash)
	assert.NotContains(t, hash, raw)
}

// Determinista: es lo que permite BUSCAR por el hash. Con bcrypt, el mismo
// token daría hashes distintos y no se podría indexar.
func TestHashOpaqueEsDeterminista(t *testing.T) {
	raw, hash, err := token.NewOpaque()
	require.NoError(t, err)

	assert.Equal(t, hash, token.HashOpaque(raw))
	assert.Equal(t, token.HashOpaque(raw), token.HashOpaque(raw))
}

func TestHashOpaqueDistingueEntradas(t *testing.T) {
	assert.NotEqual(t, token.HashOpaque("uno"), token.HashOpaque("dos"))
}

// El token viaja en JSON y a veces en URLs: no debe llevar caracteres que haya
// que escapar.
func TestElTokenEsSeguroEnURLs(t *testing.T) {
	raw, _, err := token.NewOpaque()
	require.NoError(t, err)

	assert.NotContains(t, raw, "+")
	assert.NotContains(t, raw, "/")
	assert.NotContains(t, raw, "=")
}

func TestEqualHash(t *testing.T) {
	_, hash, err := token.NewOpaque()
	require.NoError(t, err)

	assert.True(t, token.EqualHash(hash, hash))
	assert.False(t, token.EqualHash(hash, token.HashOpaque("otro")))
	assert.False(t, token.EqualHash(hash, ""))
}
