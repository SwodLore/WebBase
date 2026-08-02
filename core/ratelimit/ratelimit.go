// Package ratelimit limita cuántas peticiones admite cada cliente.
//
// ⚠️ El estado vive EN MEMORIA, y eso tiene una consecuencia que hay que tener
// clara: con varias réplicas, cada una lleva su propia cuenta. Tres instancias
// con un límite de 60/min dejan pasar 180/min en total, y un reinicio borra
// todos los contadores.
//
// Para un despliegue de una sola instancia es suficiente y no añade
// dependencias. En cuanto haya varias, esto se sustituye por un limitador
// compartido en Redis, y el interface de core/middleware.Limiter está pensado
// justo para que ese cambio sea de una línea en el container.
package ratelimit

import (
	"sync"
	"time"

	"golang.org/x/time/rate"
)

// Limiter reparte cuotas por clave: una IP, un usuario, una clave de API.
//
// Usa el algoritmo del cubo de fichas (token bucket): el cubo se rellena a un
// ritmo constante y cada petición gasta una ficha. Si el cubo está vacío, se
// rechaza.
//
// La gracia frente a "N peticiones por minuto" a secas es que admite ráfagas
// sin castigarlas: un cliente que no ha pedido nada en un rato tiene el cubo
// lleno y puede gastar de golpe hasta `burst`. Un contador por ventana fija, en
// cambio, deja pasar el doble del límite justo en el cambio de ventana.
type Limiter struct {
	mu       sync.Mutex
	visitors map[string]*visitor

	rate  rate.Limit
	burst int
	ttl   time.Duration

	stop chan struct{}
	once sync.Once
}

type visitor struct {
	limiter  *rate.Limiter
	lastSeen time.Time
}

// New construye un limitador.
//
// perMinute es el ritmo sostenido; burst, cuántas peticiones seguidas se toleran
// partiendo del reposo. ttl es cuánto se recuerda a un cliente inactivo.
func New(perMinute, burst int, ttl time.Duration) *Limiter {
	l := &Limiter{
		visitors: make(map[string]*visitor),
		rate:     rate.Limit(float64(perMinute) / 60.0),
		burst:    burst,
		ttl:      ttl,
		stop:     make(chan struct{}),
	}

	// Sin esta goroutina, el mapa crece con cada IP que aparece y no se vacía
	// nunca. Es una fuga de memoria lenta pero segura, y además un vector de
	// ataque: basta con enviar peticiones desde direcciones falsificadas para
	// llenar la memoria del proceso.
	go l.cleanupLoop()

	return l
}

// Allow indica si la clave puede hacer una petición ahora, y consume una ficha
// si puede.
func (l *Limiter) Allow(key string) bool {
	l.mu.Lock()
	v, ok := l.visitors[key]
	if !ok {
		v = &visitor{limiter: rate.NewLimiter(l.rate, l.burst)}
		l.visitors[key] = v
	}
	v.lastSeen = time.Now()
	l.mu.Unlock()

	// Allow() fuera del candado: es seguro para uso concurrente y tiene su
	// propio bloqueo interno. Mantener el nuestro aquí serializaría todas las
	// peticiones del servidor a través de un único mutex.
	return v.limiter.Allow()
}

// Retry estima cuánto hay que esperar para volver a tener ficha.
//
// Es lo que se envía en la cabecera Retry-After. Sin ella, un cliente educado
// no sabe cuándo reintentar y acaba haciendo exactamente lo que no queremos:
// reintentar en bucle.
//
// Solo CONSULTA: no debe gastar nada, o preguntar cuánto falta acabaría
// costando la ficha por la que se preguntaba.
//
// El camino evidente —Reserve() para ver el retraso y Cancel() para devolver la
// ficha— no sirve, y es una trampa sutil: Cancel() solo restituye si el momento
// reservado aún no ha llegado, y cuando hay fichas disponibles ese momento es
// AHORA, así que para cuando se llama a Cancel ya ha pasado y la ficha se queda
// gastada. Tokens() lee el estado sin tocarlo.
func (l *Limiter) Retry(key string) time.Duration {
	l.mu.Lock()
	v, ok := l.visitors[key]
	l.mu.Unlock()

	if !ok || l.rate <= 0 {
		return 0
	}

	disponibles := v.limiter.Tokens()
	if disponibles >= 1 {
		return 0
	}

	// A l.rate fichas por segundo, completar la fracción que falta cuesta
	// (1 - disponibles) / rate segundos.
	segundos := (1 - disponibles) / float64(l.rate)
	return time.Duration(segundos * float64(time.Second))
}

// Len es el número de clientes recordados. Para tests y métricas.
func (l *Limiter) Len() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.visitors)
}

// Close detiene la limpieza. Lo llama el Close del container.
//
// sync.Once para que llamarlo dos veces no cierre un canal ya cerrado, que sería
// un pánico. Un Close idempotente es lo mínimo que se le pide a algo que se
// libera desde un defer.
func (l *Limiter) Close() error {
	l.once.Do(func() { close(l.stop) })
	return nil
}

func (l *Limiter) cleanupLoop() {
	// Se barre a un tercio del ttl: lo bastante seguido para que la memoria no
	// crezca, lo bastante espaciado para no despertar al proceso sin motivo.
	ticker := time.NewTicker(l.ttl / 3)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			l.evict()
		case <-l.stop:
			return
		}
	}
}

// evict olvida a los clientes inactivos.
//
// Olvidar a alguien le devuelve el cubo lleno, así que el ttl debe ser mayor
// que el tiempo que tarda un cubo vacío en rellenarse. Si no, esperar en
// silencio a que te olviden sería más rápido que esperar a recargar.
func (l *Limiter) evict() {
	corte := time.Now().Add(-l.ttl)

	l.mu.Lock()
	defer l.mu.Unlock()

	for key, v := range l.visitors {
		if v.lastSeen.Before(corte) {
			delete(l.visitors, key)
		}
	}
}
