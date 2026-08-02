package middleware

import (
	"math"
	"net"
	"net/http"
	"strconv"
	"time"

	"github.com/SwodLore/web-base/core/errs"
	"github.com/SwodLore/web-base/core/httpx"
	"github.com/SwodLore/web-base/core/identity"
)

// Limiter es lo que el middleware necesita de un limitador.
//
// Interface del lado del consumidor otra vez, y aquí tiene un valor muy
// concreto: *ratelimit.Limiter guarda el estado en memoria y no sirve con varias
// réplicas. El día que haga falta un limitador compartido en Redis, basta con
// que implemente estos dos métodos; ni este archivo ni los módulos cambian.
type Limiter interface {
	Allow(key string) bool
	Retry(key string) time.Duration
}

// KeyFunc decide a quién se le cuenta la petición.
type KeyFunc func(r *http.Request) string

// RateLimit rechaza las peticiones que superan la cuota de su clave.
func RateLimit(l Limiter, key KeyFunc) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			k := key(r)

			if l.Allow(k) {
				next.ServeHTTP(w, r)
				return
			}

			espera := l.Retry(k)

			// Retry-After va en segundos enteros y hacia arriba: redondear
			// hacia abajo haría que un cliente obediente reintentara justo
			// antes de tiempo y se llevara otro 429.
			segundos := int(math.Ceil(espera.Seconds()))
			if segundos < 1 {
				segundos = 1
			}
			w.Header().Set("Retry-After", strconv.Itoa(segundos))

			httpx.Error(w, r, errs.TooManyRequests(
				"demasiadas peticiones, inténtalo de nuevo en %d segundos", segundos))
		})
	}
}

// ByIP cuenta las peticiones por dirección de origen.
//
// Es el criterio por defecto y el más burdo: detrás de un NAT corporativo o de
// una operadora móvil, cientos de personas comparten IP y comparten cuota. Por
// eso el límite general debe ser generoso; los estrictos van en rutas concretas.
//
// Ojo con la fiabilidad del dato: si HTTP_TRUST_PROXY está activo sin un proxy
// delante que reescriba X-Forwarded-For, cualquiera puede falsear su IP y saltarse
// esto poniendo una distinta en cada petición.
func ByIP(r *http.Request) string {
	// RemoteAddr viene como "ip:puerto". El puerto cambia en cada conexión, así
	// que incluirlo daría una clave nueva por petición y no limitaría nada.
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// ByUser cuenta por usuario autenticado, y cae en la IP si no hay sesión.
//
// Para rutas caras detrás de autenticación: así un usuario con muchos
// dispositivos no se penaliza a sí mismo, y quien comparte IP con él tampoco.
func ByUser(r *http.Request) string {
	if id, ok := identity.From(r.Context()); ok {
		return "user:" + id.UserID.String()
	}
	return "ip:" + ByIP(r)
}
