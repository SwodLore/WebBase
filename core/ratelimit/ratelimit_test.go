package ratelimit_test

import (
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/SwodLore/web-base/core/ratelimit"
)

func TestPermiteHastaElBurst(t *testing.T) {
	l := ratelimit.New(60, 5, time.Minute)
	defer l.Close()

	for i := range 5 {
		assert.True(t, l.Allow("ip"), "la petición %d debería pasar", i+1)
	}

	assert.False(t, l.Allow("ip"), "la sexta agota el cubo")
}

// Cada clave tiene su propio cubo: que un cliente abuse no debe afectar al resto.
func TestCadaClaveTieneSuCuota(t *testing.T) {
	l := ratelimit.New(60, 2, time.Minute)
	defer l.Close()

	assert.True(t, l.Allow("uno"))
	assert.True(t, l.Allow("uno"))
	assert.False(t, l.Allow("uno"), "el primero agotó su cuota")

	assert.True(t, l.Allow("dos"), "el segundo no debería verse afectado")
}

// El cubo se rellena con el tiempo: 600/min es una ficha cada 100 ms.
func TestElCuboSeRellena(t *testing.T) {
	l := ratelimit.New(600, 1, time.Minute)
	defer l.Close()

	assert.True(t, l.Allow("ip"))
	assert.False(t, l.Allow("ip"))

	time.Sleep(150 * time.Millisecond)

	assert.True(t, l.Allow("ip"), "debería haberse rellenado")
}

// Retry-After sin este dato haría que un cliente obediente reintentara a ciegas.
func TestRetryEstimaLaEspera(t *testing.T) {
	l := ratelimit.New(60, 1, time.Minute) // una ficha por segundo
	defer l.Close()

	assert.Zero(t, l.Retry("desconocida"), "una clave que nunca pidió nada no espera")

	l.Allow("ip")
	espera := l.Retry("ip")

	assert.Positive(t, espera)
	assert.LessOrEqual(t, espera, time.Second)
}

// Retry solo consulta: no debe gastar la ficha que estaba preguntando.
func TestRetryNoConsumeFichas(t *testing.T) {
	l := ratelimit.New(60, 3, time.Minute)
	defer l.Close()

	l.Allow("ip")
	for range 10 {
		l.Retry("ip")
	}

	assert.True(t, l.Allow("ip"), "aún deberían quedar fichas")
	assert.True(t, l.Allow("ip"))
	assert.False(t, l.Allow("ip"))
}

// Sin la limpieza, el mapa crece con cada IP vista y no se vacía nunca: una
// fuga de memoria lenta, y un vector de ataque con direcciones falsificadas.
func TestOlvidaALosClientesInactivos(t *testing.T) {
	// ttl de 150 ms -> barre cada 50 ms.
	l := ratelimit.New(60, 1, 150*time.Millisecond)
	defer l.Close()

	l.Allow("uno")
	l.Allow("dos")
	assert.Equal(t, 2, l.Len())

	assert.Eventually(t, func() bool { return l.Len() == 0 },
		2*time.Second, 25*time.Millisecond,
		"la limpieza debería haber vaciado el mapa")
}

// Close se llama desde un defer del container; llamarlo dos veces no debe
// provocar un pánico por cerrar un canal ya cerrado.
func TestCloseEsIdempotente(t *testing.T) {
	l := ratelimit.New(60, 1, time.Minute)

	assert.NoError(t, l.Close())
	assert.NotPanics(t, func() { _ = l.Close() })
}

// El limitador lo usan todas las peticiones a la vez: el acceso concurrente
// tiene que ser seguro. Este test cobra sentido con -race.
func TestUsoConcurrente(t *testing.T) {
	l := ratelimit.New(6000, 100, time.Minute)
	defer l.Close()

	var wg sync.WaitGroup
	for i := range 50 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			clave := string(rune('a' + i%5))
			for range 20 {
				l.Allow(clave)
				l.Retry(clave)
			}
		}()
	}
	wg.Wait()

	assert.Equal(t, 5, l.Len())
}
