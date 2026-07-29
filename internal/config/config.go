package config

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/ilyakaznacheev/cleanenv"
	"github.com/joho/godotenv"
)

type Config struct {
	Env string `env:"APP_ENV" env-default:"development"`
	// BaseURL solo se define en producción, donde hay un reverse proxy delante
	// y la URL pública no se puede deducir del host y el puerto internos.
	// Vacía en desarrollo: PublicURL la arma sola.
	BaseURL string `env:"APP_BASE_URL"`
	HTTP    HTTPConfig
}

type HTTPConfig struct {
	Host         string        `env:"HTTP_HOST" env-default:"http://localhost"`
	Port         string        `env:"HTTP_PORT" env-default:"8080"`
	ReadTimeout  time.Duration `env:"HTTP_READ_TIMEOUT" env-default:"10s"`
	WriteTimeout time.Duration `env:"HTTP_WRITE_TIMEOUT" env-default:"10s"`
	CORSOrigins  []string      `env:"HTTP_CORS_ORIGINS" env-default:"*" env-separator:","`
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
//	1. variables de entorno reales   (producción, Docker, CI)
//	2. el archivo .env               (tu máquina)
//	3. los env-default de los tags   (último recurso)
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
