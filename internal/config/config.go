package config

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/ilyakaznacheev/cleanenv"
	"github.com/joho/godotenv"
)

// EnvProduction es el valor de APP_ENV que activa el comportamiento de
// producción: logs en JSON y sin atajos de desarrollo.
const EnvProduction = "production"

type Config struct {
	Env string `env:"APP_ENV" env-default:"development"`
	// BaseURL solo se define en producción, donde hay un reverse proxy delante
	// y la URL pública no se puede deducir del host y el puerto internos.
	// Vacía en desarrollo: PublicURL la arma sola.
	BaseURL string `env:"APP_BASE_URL"`
	// LogLevel: debug | info | warn | error.
	LogLevel  string `env:"LOG_LEVEL" env-default:"info"`
	HTTP      HTTPConfig
	DB        DBConfig
	Security  SecurityConfig
	RateLimit RateLimitConfig
}

type RateLimitConfig struct {
	// Enabled permite apagarlo entero. Útil en tests y en entornos internos.
	Enabled bool `env:"RATE_LIMIT_ENABLED" env-default:"true"`

	// PerMinute y Burst son el límite general, por IP.
	//
	// Generoso a propósito: detrás de un NAT corporativo o de una operadora
	// móvil, cientos de personas comparten dirección y comparten cuota. Este
	// límite es contra el abuso evidente, no un control de acceso.
	PerMinute int `env:"RATE_LIMIT_PER_MINUTE" env-default:"120"`
	Burst     int `env:"RATE_LIMIT_BURST" env-default:"40"`

	// AuthPerMinute y AuthBurst se aplican a login y registro.
	//
	// Mucho más estricto: es la diferencia entre que probar un millón de
	// contraseñas cueste horas o cueste meses. bcrypt ya lo encarece, pero
	// bcrypt gasta CPU DE TU SERVIDOR, así que sin límite el ataque de fuerza
	// bruta es además una denegación de servicio.
	AuthPerMinute int `env:"RATE_LIMIT_AUTH_PER_MINUTE" env-default:"10"`
	AuthBurst     int `env:"RATE_LIMIT_AUTH_BURST" env-default:"5"`

	// TTL es cuánto se recuerda a un cliente inactivo.
	//
	// Debe ser MAYOR que lo que tarda un cubo vacío en rellenarse: olvidar a un
	// cliente le devuelve el cubo lleno, así que si el ttl fuera corto,
	// esperar a que te olviden sería más rápido que esperar a recargar.
	TTL time.Duration `env:"RATE_LIMIT_TTL" env-default:"10m"`
}

type SecurityConfig struct {
	// BcryptCost es el factor de trabajo del hash de contraseñas. 0 usa el
	// valor por defecto de la librería (10).
	//
	// Cada punto DUPLICA el tiempo de cálculo, y esa lentitud es justo lo que
	// protege contra la fuerza bruta. Súbelo cuando el hardware mejore, y
	// bájalo solo en tests: con 10, cifrar tarda unos 60 ms, y una suite que
	// cree decenas de usuarios se iría a varios segundos solo en esto.
	BcryptCost int `env:"BCRYPT_COST" env-default:"0"`

	// JWTSecret firma los tokens de acceso. Mínimo 32 caracteres.
	//
	// Sin valor por defecto A PROPÓSITO. Una clave por defecto acabaría en
	// producción algún día, y quien conozca este repositorio podría firmarse un
	// token de administrador. En desarrollo, si está vacía, se genera una
	// aleatoria al arrancar (ver EnsureJWTSecret); en producción, el arranque
	// falla.
	JWTSecret string `env:"JWT_SECRET"`

	// JWTIssuer identifica a quién emitió el token. Se verifica al validarlo,
	// para que un token de otro sistema que comparta clave no sirva aquí.
	JWTIssuer string `env:"JWT_ISSUER" env-default:"web-base"`

	// AccessTokenTTL es lo que dura un token de acceso.
	//
	// Corto a propósito: un JWT no se puede revocar, así que esta duración es
	// la ventana máxima en la que un token robado sigue funcionando.
	AccessTokenTTL time.Duration `env:"ACCESS_TOKEN_TTL" env-default:"15m"`

	// RefreshTokenTTL es lo que dura una sesión sin volver a escribir la
	// contraseña. 168h = 7 días.
	RefreshTokenTTL time.Duration `env:"REFRESH_TOKEN_TTL" env-default:"168h"`
}

// EnsureJWTSecret garantiza que hay clave de firma.
//
// En producción exige que venga del entorno. En desarrollo genera una aleatoria
// y avisa: la aplicación arranca —clonar el repositorio y ejecutarlo tiene que
// funcionar— pero cada reinicio invalida las sesiones abiertas, que es
// justamente el recordatorio de que falta configurarla.
//
// Devuelve true si la generó.
func (c *Config) EnsureJWTSecret() (bool, error) {
	if c.Security.JWTSecret != "" {
		return false, nil
	}

	if c.IsProduction() {
		return false, errors.New("config: JWT_SECRET es obligatorio en producción")
	}

	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return false, fmt.Errorf("config: generando JWT_SECRET: %w", err)
	}

	c.Security.JWTSecret = base64.RawURLEncoding.EncodeToString(buf)
	return true, nil
}

type DBConfig struct {
	Host     string `env:"DB_HOST" env-default:"localhost"`
	Port     string `env:"DB_PORT" env-default:"5432"`
	User     string `env:"DB_USER" env-default:"webbase"`
	Password string `env:"DB_PASSWORD"`
	Name     string `env:"DB_NAME" env-default:"webbase"`

	// SSLMode: disable en local, require o verify-full en producción.
	SSLMode string `env:"DB_SSLMODE" env-default:"disable"`

	// MaxOpenConns es el techo de conexiones simultáneas de ESTE proceso.
	//
	// Multiplícalo por el número de instancias que despliegas y compáralo con
	// el max_connections de Postgres (100 por defecto): tres réplicas a 40 ya
	// se pasan, y las conexiones sobrantes fallan al abrirse. Más grande no es
	// mejor; Postgres rinde peor con cientos de conexiones que con decenas.
	MaxOpenConns int `env:"DB_MAX_OPEN_CONNS" env-default:"25"`

	// MaxIdleConns son las conexiones que se mantienen abiertas sin uso, listas
	// para la siguiente petición. Si es 0, cada petición paga un handshake TCP
	// y un arranque de sesión.
	MaxIdleConns int `env:"DB_MAX_IDLE_CONNS" env-default:"5"`

	// ConnMaxLifetime jubila las conexiones pasado un tiempo, aunque estén
	// sanas. Es lo que permite que un balanceador o un failover de Postgres
	// redistribuyan la carga en lugar de encontrarse conexiones eternas
	// pegadas al nodo antiguo.
	ConnMaxLifetime time.Duration `env:"DB_CONN_MAX_LIFETIME" env-default:"1h"`
	ConnMaxIdleTime time.Duration `env:"DB_CONN_MAX_IDLE_TIME" env-default:"10m"`

	// SlowQueryThreshold marca a partir de cuándo una consulta se registra como
	// lenta. Es la forma barata de encontrar los índices que faltan.
	SlowQueryThreshold time.Duration `env:"DB_SLOW_QUERY_THRESHOLD" env-default:"200ms"`

	// LogQueries registra TODAS las consultas con su SQL y su duración.
	// Utilísimo en desarrollo, ruidoso y caro en producción.
	LogQueries bool `env:"DB_LOG_QUERIES" env-default:"false"`

	// AutoMigrate ejecuta las migraciones pendientes al arrancar.
	//
	// Cómodo en desarrollo y en despliegues de una sola instancia. Con varias
	// réplicas arrancando a la vez conviene desactivarlo y migrar en un paso
	// aparte del despliegue: golang-migrate toma un lock de Postgres, así que
	// no corrompe nada, pero las demás réplicas se quedan esperando.
	AutoMigrate bool `env:"DB_AUTO_MIGRATE" env-default:"true"`
}

// DSN es la cadena de conexión en formato clave=valor.
//
// No se usa el formato URL (postgres://usuario:contraseña@host/base) a
// propósito: una contraseña con @, / o # rompe el parseo de la URL de formas
// silenciosas y difíciles de depurar. El formato clave=valor no tiene ese
// problema.
func (d DBConfig) DSN() string {
	return fmt.Sprintf(
		"host=%s port=%s user=%s password=%s dbname=%s sslmode=%s TimeZone=UTC",
		d.Host, d.Port, d.User, d.Password, d.Name, d.SSLMode,
	)
}

type HTTPConfig struct {
	Host string `env:"HTTP_HOST" env-default:"http://localhost"`
	Port string `env:"HTTP_PORT" env-default:"8080"`

	// ReadTimeout y WriteTimeout acotan a los clientes lentos. Sin ellos, una
	// conexión que envía un byte por minuto retiene un descriptor de fichero
	// indefinidamente.
	//
	// WriteTimeout debe ser MAYOR que RequestTimeout: si el servidor corta la
	// conexión antes de que el handler pueda responder, el cliente ve una
	// conexión rota en lugar del error que le explicaría qué pasó.
	ReadTimeout  time.Duration `env:"HTTP_READ_TIMEOUT" env-default:"10s"`
	WriteTimeout time.Duration `env:"HTTP_WRITE_TIMEOUT" env-default:"20s"`
	IdleTimeout  time.Duration `env:"HTTP_IDLE_TIMEOUT" env-default:"120s"`

	// RequestTimeout es el plazo del context de cada petición: lo que puede
	// tardar el handler, incluidas sus consultas a la base de datos.
	RequestTimeout time.Duration `env:"HTTP_REQUEST_TIMEOUT" env-default:"10s"`

	// MaxBodyBytes es el tamaño máximo del cuerpo. 1 MiB por defecto.
	MaxBodyBytes int64 `env:"HTTP_MAX_BODY_BYTES" env-default:"1048576"`

	// HSTS activa Strict-Transport-Security. SOLO con HTTPS: activarla en un
	// dominio sin certificado válido deja a los navegadores negándose a
	// conectar, y no hay forma de retirarla antes de que caduque.
	HSTS bool `env:"HTTP_HSTS" env-default:"false"`

	// Docs expone Swagger UI en /swagger.
	//
	// Activado por defecto porque una base que se clona debe enseñar su API
	// desde el primer arranque. En producción es una decisión tuya: para una API
	// pública documentada está bien; para una interna, publicar el mapa completo
	// de endpoints le ahorra trabajo a quien quiera atacarla. Si lo dejas
	// activo en producción, el arranque te lo recuerda.
	Docs bool `env:"HTTP_DOCS" env-default:"true"`

	// ShutdownTimeout es lo que esperamos a las peticiones en vuelo al apagar.
	// Debe ser menor que el plazo que te da el orquestador antes del SIGKILL
	// (30s por defecto en Kubernetes).
	ShutdownTimeout time.Duration `env:"HTTP_SHUTDOWN_TIMEOUT" env-default:"15s"`

	CORSOrigins []string `env:"HTTP_CORS_ORIGINS" env-default:"*" env-separator:","`

	// TrustProxy activa la lectura de X-Forwarded-For para determinar la IP del
	// cliente. Solo debe estar activo si hay un reverse proxy delante que
	// reescriba esa cabecera; si no, cualquiera puede falsear su IP.
	TrustProxy bool `env:"HTTP_TRUST_PROXY" env-default:"false"`
}

// IsProduction indica si la aplicación corre en modo producción.
func (c Config) IsProduction() bool {
	return c.Env == EnvProduction
}

// Addr es la dirección donde escucha el proceso, por ejemplo ":8080".
//
// Va sin host a propósito: los dos puntos solos significan "todas las
// interfaces". Poner "localhost:8080" haría que dentro de un contenedor nadie
// pueda alcanzar el servidor desde fuera.
func (h HTTPConfig) Addr() string {
	return ":" + h.Port
}

// PublicURL es cómo ve el mundo a esta API, ya con host y puerto unidos.
//
// En desarrollo se arma con HTTP_HOST + HTTP_PORT -> http://localhost:8080.
// En producción se define APP_BASE_URL y esa gana, porque detrás de un proxy
// el puerto interno (8080) no aparece en la URL pública (443 implícito).
func (c Config) PublicURL() string {
	if c.BaseURL != "" {
		return strings.TrimRight(c.BaseURL, "/")
	}
	return c.HTTP.Host + ":" + c.HTTP.Port
}

// Load lee la configuración con esta precedencia, de mayor a menor:
//
//  1. variables de entorno reales   (producción, Docker, CI)
//  2. el archivo .env               (tu máquina)
//  3. los env-default de los tags   (último recurso)
//
// El .env es opcional: si no existe se usan solo las variables del sistema,
// que es exactamente el caso de un contenedor.
func Load(path string) (*Config, error) {
	if _, err := os.Stat(path); err == nil {
		// godotenv.Load NO pisa las variables que ya existen en el entorno.
		// cleanenv.ReadConfig sí lo haría, y entonces un .env olvidado dentro
		// de una imagen anularía la configuración real de producción.
		if err := godotenv.Load(path); err != nil {
			return nil, fmt.Errorf("config: leyendo %s: %w", path, err)
		}
	}

	var cfg Config
	if err := cleanenv.ReadEnv(&cfg); err != nil {
		return nil, fmt.Errorf("config: leyendo entorno: %w", err)
	}

	return &cfg, nil
}
