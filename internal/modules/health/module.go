// Package health expone los endpoints de estado del servicio.
//
// Son DOS y responden a preguntas distintas. Confundirlas es un error caro:
//
//	/health  ¿el proceso está vivo?           -> si falla, REINÍCIAME
//	/ready   ¿puede atender peticiones?       -> si falla, SÁCAME DEL BALANCEADOR
//
// Si /health comprobara la base de datos, un corte de red de treinta segundos
// haría que el orquestador reiniciara todas las réplicas a la vez. Al volver,
// se encontrarían la misma base de datos caída y volverían a reiniciarse: un
// bucle de reinicios provocado por un fallo del que la aplicación no tenía
// culpa y del que se habría recuperado sola.
//
// Es además el módulo más pequeño que se puede escribir, así que sirve de
// ejemplo de referencia del contrato module.Module.
package health

import (
	"context"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SwodLore/web-base/core/httpx"
	"github.com/SwodLore/web-base/core/logger"
	"github.com/SwodLore/web-base/core/module"
)

var _ module.Module = (*Module)(nil)

// Checker es algo cuyo estado se puede consultar: una base de datos, una caché,
// un servicio externo del que dependes.
//
// Fíjate DÓNDE está declarado este interface: aquí, en el paquete que lo
// consume, no junto a las implementaciones. Es la regla de oro de las
// dependencias en Go, y tiene dos consecuencias concretas:
//
//   - *database.DB satisface este interface sin importar este paquete y sin
//     saber que existe. La dependencia apunta hacia aquí, no desde aquí.
//   - El interface tiene exactamente los dos métodos que este módulo usa. Si lo
//     declarara el paquete database, tendría veinte, y un doble de pruebas
//     tendría que implementarlos todos.
type Checker interface {
	// Name identifica la comprobación en la respuesta: "database", "redis"…
	Name() string
	// Check devuelve nil si el componente está operativo.
	Check(ctx context.Context) error
}

// checkTimeout acota lo que puede tardar una comprobación.
//
// Sin esto, una base de datos que no responde deja colgado el endpoint, y el
// orquestador —que lo consulta para decidir si el proceso sigue en pie— se queda
// esperando en lugar de actuar.
const checkTimeout = 2 * time.Second

// Module implementa module.Module para los chequeos de estado.
type Module struct {
	checkers []Checker
}

// New construye el módulo con los componentes que debe vigilar.
//
// Es variádica para que llamarla sin comprobaciones —health.New()— siga siendo
// válido: entonces /ready solo confirma que el proceso responde.
func New(checkers ...Checker) *Module {
	return &Module{checkers: checkers}
}

func (m *Module) Name() string { return "health" }

func (m *Module) Mount(r chi.Router) {
	r.Get("/health", m.live)
	r.Get("/ready", m.ready)
}

type checkResult struct {
	Status string `json:"status"` // ok | error
}

type liveResponse struct {
	Status string `json:"status"` // ok
}

type readyResponse struct {
	Status string                 `json:"status"` // ok | degraded
	Checks map[string]checkResult `json:"checks,omitempty"`
}

// live atiende GET /health: ¿el proceso está vivo?
//
//	@Summary		Sonda de vida
//	@Description	Responde 200 mientras el proceso atienda peticiones. NO comprueba la base de datos a propósito: su fallo provoca un reinicio del contenedor, y un corte pasajero no debe reiniciar nada.
//	@Tags			estado
//	@Produce		json
//	@Success		200	{object}	liveResponse
//	@Router			/health [get]
//
// No comprueba NADA a propósito. Que este handler se ejecute ya demuestra lo
// único que la sonda de vida quiere saber: que el proceso corre, que el
// servidor HTTP acepta conexiones y que el router funciona.
//
// La tentación de añadirle comprobaciones es fuerte y hay que resistirla: lo
// que responde este endpoint decide si te reinician.
func (m *Module) live(w http.ResponseWriter, r *http.Request) {
	httpx.OK(w, liveResponse{Status: "ok"})
}

// ready atiende GET /ready: ¿puede atender peticiones?
//
//	@Summary		Sonda de disponibilidad
//	@Description	Comprueba los componentes de los que depende. Un 503 saca la instancia del balanceador sin reiniciarla.
//	@Tags			estado
//	@Produce		json
//	@Success		200	{object}	readyResponse
//	@Failure		503	{object}	readyResponse	"Algún componente no responde"
//	@Router			/ready [get]
//
// Aquí sí se comprueba todo. Responde 200 si el servicio está operativo y 503
// si algo falla; con el 503, el balanceador deja de mandarle tráfico y se lo da
// a otra réplica, sin reiniciar nada.
func (m *Module) ready(w http.ResponseWriter, r *http.Request) {
	// El plazo cuelga del context de la petición: si el cliente se va, las
	// comprobaciones se cancelan solas en lugar de seguir ocupando conexiones.
	ctx, cancel := context.WithTimeout(r.Context(), checkTimeout)
	defer cancel()

	results := make(map[string]checkResult, len(m.checkers))
	healthy := true

	// En paralelo, no en serie: con tres componentes lentos, en serie sumarías
	// sus tiempos y el plazo global saltaría por acumulación.
	var (
		mu sync.Mutex
		wg sync.WaitGroup
	)

	for _, c := range m.checkers {
		wg.Add(1)

		// Desde Go 1.22 cada vuelta del bucle tiene su propia variable c, así
		// que la goroutine captura la correcta. Antes hacía falta pasarla como
		// argumento, y olvidarlo era el bug clásico de Go.
		go func() {
			defer wg.Done()

			err := c.Check(ctx)

			mu.Lock()
			defer mu.Unlock()

			if err != nil {
				healthy = false
				results[c.Name()] = checkResult{Status: "error"}

				// El motivo del fallo se registra pero no se devuelve. Estas
				// rutas suelen estar expuestas sin autenticar, y un "connection
				// refused 10.0.3.14:5432" en la respuesta es un mapa de tu red
				// gratis. Es la misma frontera que impone core/errs.
				logger.From(ctx).Error("comprobación de estado fallida",
					slog.String("check", c.Name()),
					slog.Any("error", err),
				)
				return
			}

			results[c.Name()] = checkResult{Status: "ok"}
		}()
	}

	wg.Wait()

	resp := readyResponse{Status: "ok", Checks: results}
	if !healthy {
		resp.Status = "degraded"
		httpx.JSON(w, http.StatusServiceUnavailable, resp)
		return
	}

	httpx.OK(w, resp)
}
