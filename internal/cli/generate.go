package cli

import (
	"bytes"
	"embed"
	"fmt"
	"go/format"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"text/template"
)

// plantillas van EMBEBIDAS en el binario, no leídas del disco.
//
// Así `webbase` funciona desde cualquier directorio y se puede instalar con
// `go install` sin arrastrar una carpeta de plantillas al lado.
//
//go:embed templates/*.tmpl
var plantillas embed.FS

// ModuleData son los nombres derivados que reciben las plantillas.
//
// Todos salen de UNA sola palabra escrita por quien ejecuta el comando. Es lo
// que evita que un módulo acabe con el paquete en plural y la tabla en singular
// porque su autor se despistó.
type ModuleData struct {
	Package  string // posts        — nombre del paquete y de la carpeta
	Type     string // Post         — el struct del modelo
	Var      string // post         — variable de una instancia
	Plural   string // posts        — para los textos
	Table    string // posts        — la tabla de PostgreSQL
	Route    string // posts        — el segmento de la URL
	Resource string // post         — para los mensajes "X no encontrado"
	Module   string // github.com/… — la ruta del módulo Go
}

// NewModuleData deriva todos los nombres a partir del que se escribió.
//
// Acepta cualquier forma —"post", "posts", "BlogPost", "blog-posts"— y produce
// siempre lo mismo.
func NewModuleData(nombre, rutaModulo string) (ModuleData, error) {
	limpio := strings.TrimSpace(nombre)
	if limpio == "" {
		return ModuleData{}, fmt.Errorf("el nombre del módulo no puede estar vacío")
	}

	snake := Snake(limpio)
	singular := Singular(snake)
	plural := Plural(singular)

	if !identificadorValido(plural) {
		return ModuleData{}, fmt.Errorf(
			"%q no sirve como nombre de paquete: usa solo letras, números y guiones bajos, empezando por letra", nombre)
	}

	if reservadas[plural] {
		return ModuleData{}, fmt.Errorf(
			"el paquete se llamaría %q, que es una palabra reservada de Go", plural)
	}

	if conflictivas[plural] {
		return ModuleData{}, fmt.Errorf(
			"el paquete se llamaría %q, igual que un paquete de la biblioteca estándar.\n"+
				"Cualquier archivo que necesite los dos tendría que renombrar uno con un alias.\n"+
				"Elige otro nombre, por ejemplo %q", plural, plural+"_app")
	}

	return ModuleData{
		Package:  plural,
		Type:     Pascal(singular),
		Var:      Camel(singular),
		Plural:   plural,
		Table:    plural,
		Route:    strings.ReplaceAll(plural, "_", "-"),
		Resource: strings.ReplaceAll(singular, "_", " "),
		Module:   rutaModulo,
	}, nil
}

var identificador = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

func identificadorValido(s string) bool { return identificador.MatchString(s) }

// reservadas son las palabras clave de Go, que no pueden ser nombre de paquete.
//
// Casi nunca saltan, porque pluralizar las esquiva: "type" acaba siendo "types",
// que es perfectamente legal. Está por si acaso, no porque sea el caso común.
var reservadas = map[string]bool{
	"break": true, "case": true, "chan": true, "const": true, "continue": true,
	"default": true, "defer": true, "else": true, "fallthrough": true, "for": true,
	"func": true, "go": true, "goto": true, "if": true, "import": true,
	"interface": true, "map": true, "package": true, "range": true, "return": true,
	"select": true, "struct": true, "switch": true, "type": true, "var": true,
}

// conflictivas son nombres de paquetes de la biblioteca estándar.
//
// Este es el filtro que de verdad importa. Un módulo llamado "errors" o
// "strings" compila, pero cualquier archivo que necesite el paquete estándar Y
// el tuyo tendría que renombrar uno con un alias. Y ocurre más de lo que parece:
// "error" -> "errors", "string" -> "strings", "time" -> "times" (este sí es
// distinto y se admite).
var conflictivas = map[string]bool{
	"errors": true, "strings": true, "bytes": true, "context": true,
	"testing": true, "sort": true, "sync": true, "flag": true, "log": true,
	"path": true, "regexp": true, "strconv": true, "unicode": true,
	"embed": true, "hash": true, "crypto": true, "encoding": true,
	"database": true, "reflect": true, "runtime": true, "os": true, "io": true,
	"fmt": true, "net": true, "http": true, "json": true, "math": true,
	"time": true, "bufio": true, "slices": true, "maps": true, "iter": true,
}

// archivosGenerados relaciona cada plantilla con su destino.
//
// La ruta lleva {{.Package}} porque también se procesa como plantilla.
var archivosGenerados = []struct{ plantilla, destino string }{
	{"model.go.tmpl", "internal/modules/{{.Package}}/model.go"},
	{"dto.go.tmpl", "internal/modules/{{.Package}}/dto.go"},
	{"repository.go.tmpl", "internal/modules/{{.Package}}/repository.go"},
	{"service.go.tmpl", "internal/modules/{{.Package}}/service.go"},
	{"handler.go.tmpl", "internal/modules/{{.Package}}/handler.go"},
	{"module.go.tmpl", "internal/modules/{{.Package}}/module.go"},
	{"service_test.go.tmpl", "internal/modules/{{.Package}}/service_test.go"},
}

// GenerateOptions configura la generación.
type GenerateOptions struct {
	// Root es la raíz del proyecto.
	Root string
	// DryRun enseña lo que haría sin escribir nada.
	DryRun bool
	// Force sobrescribe archivos existentes.
	Force bool
}

// GenerateModule crea un módulo completo.
func GenerateModule(out *strings.Builder, nombre string, opts GenerateOptions) error {
	rutaModulo, err := ModulePath(opts.Root)
	if err != nil {
		return err
	}

	data, err := NewModuleData(nombre, rutaModulo)
	if err != nil {
		return err
	}

	destinoDir := filepath.Join(opts.Root, "internal", "modules", data.Package)

	// Se comprueba ANTES de escribir nada. Generar la mitad de un módulo y
	// pararse a medias deja el proyecto en un estado peor que no haber
	// empezado.
	if _, err := os.Stat(destinoDir); err == nil && !opts.Force && !opts.DryRun {
		return fmt.Errorf("internal/modules/%s ya existe; usa --force para sobrescribirlo", data.Package)
	}

	// Construir todo en memoria primero, por la misma razón.
	generados := make(map[string][]byte, len(archivosGenerados)+2)

	for _, a := range archivosGenerados {
		destino, err := render(a.destino, data)
		if err != nil {
			return err
		}

		contenido, err := renderPlantilla(a.plantilla, data)
		if err != nil {
			return err
		}

		// gofmt sobre lo generado: una plantilla con la indentación algo
		// descuadrada produciría código feo, y nadie debería tener que
		// formatear a mano lo que le acaba de dar una herramienta.
		formateado, err := format.Source(contenido)
		if err != nil {
			return fmt.Errorf("la plantilla %s genera Go inválido: %w", a.plantilla, err)
		}

		generados[destino] = formateado
	}

	// Las migraciones van numeradas a continuación de las que ya existan.
	version, err := siguienteVersion(opts.Root)
	if err != nil {
		return err
	}

	for _, sufijo := range []string{"up", "down"} {
		contenido, err := renderPlantilla("migration."+sufijo+".sql.tmpl", data)
		if err != nil {
			return err
		}
		destino := fmt.Sprintf("migrations/%06d_create_%s_table.%s.sql", version, data.Table, sufijo)
		generados[destino] = contenido
	}

	// A partir de aquí ya se escribe.
	rutas := make([]string, 0, len(generados))
	for r := range generados {
		rutas = append(rutas, r)
	}
	sort.Strings(rutas)

	if opts.DryRun {
		fmt.Fprintf(out, "Se generarían %d archivos:\n\n", len(rutas))
		for _, r := range rutas {
			fmt.Fprintf(out, "  %s\n", r)
		}
		fmt.Fprintf(out, "\n(--dry-run: no se ha escrito nada)\n")
		return nil
	}

	if err := os.MkdirAll(destinoDir, 0o755); err != nil {
		return fmt.Errorf("creando %s: %w", destinoDir, err)
	}

	for _, r := range rutas {
		completa := filepath.Join(opts.Root, r)

		if err := os.MkdirAll(filepath.Dir(completa), 0o755); err != nil {
			return fmt.Errorf("creando %s: %w", filepath.Dir(completa), err)
		}
		if err := os.WriteFile(completa, generados[r], 0o644); err != nil {
			return fmt.Errorf("escribiendo %s: %w", r, err)
		}

		fmt.Fprintf(out, "  creado  %s\n", r)
	}

	escribirSiguientesPasos(out, data)
	return nil
}

// escribirSiguientesPasos explica lo único que el generador NO hace.
//
// Cablear el módulo en el container es deliberadamente manual: es una línea, y
// que la escriba una persona mantiene el container como lo que debe ser, el
// índice legible de la aplicación. Un generador que edita ese archivo por su
// cuenta acaba desordenándolo o rompiéndolo.
func escribirSiguientesPasos(out *strings.Builder, d ModuleData) {
	fmt.Fprintf(out, `
Módulo %q generado. Faltan dos pasos manuales:

1. Cablearlo en internal/container/container.go

   import "%s/internal/modules/%s"

   // ─── Repositorios ───
   %sRepo := %s.NewRepository(db)

   // ─── Servicios ───
   %sSvc := %s.NewService(%sRepo)

   // ─── Módulos ───
   %s.NewModule(%s.NewHandler(%sSvc), jwt),

2. Ajustar los campos

   - internal/modules/%s/model.go   los campos de la entidad
   - internal/modules/%s/dto.go     lo que entra y lo que sale
   - migrations/…_create_%s_table.up.sql   las columnas

   Busca los TODO. Después:  make test

`,
		d.Package,
		d.Module, d.Package,
		d.Var, d.Package,
		d.Var, d.Package, d.Var,
		d.Package, d.Package, d.Var,
		d.Package, d.Package, d.Table,
	)
}

func renderPlantilla(nombre string, data ModuleData) ([]byte, error) {
	crudo, err := plantillas.ReadFile("templates/" + nombre)
	if err != nil {
		return nil, fmt.Errorf("plantilla %s: %w", nombre, err)
	}

	// Option("missingkey=error") convierte un campo mal escrito en la plantilla
	// en un error, en vez de en un "<no value>" silencioso dentro del código
	// generado.
	t, err := template.New(nombre).Option("missingkey=error").Parse(string(crudo))
	if err != nil {
		return nil, fmt.Errorf("plantilla %s: %w", nombre, err)
	}

	var buf bytes.Buffer
	if err := t.Execute(&buf, data); err != nil {
		return nil, fmt.Errorf("plantilla %s: %w", nombre, err)
	}

	return buf.Bytes(), nil
}

func render(texto string, data ModuleData) (string, error) {
	t, err := template.New("ruta").Parse(texto)
	if err != nil {
		return "", err
	}

	var buf bytes.Buffer
	if err := t.Execute(&buf, data); err != nil {
		return "", err
	}
	return buf.String(), nil
}

var patronVersion = regexp.MustCompile(`^(\d+)_`)

// siguienteVersion es el número de migración más alto que existe, más uno.
func siguienteVersion(root string) (int, error) {
	entradas, err := os.ReadDir(filepath.Join(root, "migrations"))
	if err != nil {
		if os.IsNotExist(err) {
			return 1, nil
		}
		return 0, fmt.Errorf("leyendo migrations/: %w", err)
	}

	max := 0
	for _, e := range entradas {
		m := patronVersion.FindStringSubmatch(e.Name())
		if m == nil {
			continue
		}
		if n, err := strconv.Atoi(m[1]); err == nil && n > max {
			max = n
		}
	}

	return max + 1, nil
}

// ModulePath lee la ruta del módulo desde go.mod.
//
// Se lee y no se codifica fija para que el generador siga funcionando después
// de `make setup`, que renombra el módulo al clonar el proyecto.
func ModulePath(root string) (string, error) {
	datos, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		return "", fmt.Errorf("no encuentro go.mod (¿estás en la raíz del proyecto?): %w", err)
	}

	for line := range strings.Lines(string(datos)) {
		line = strings.TrimSpace(line)
		if ruta, ok := strings.CutPrefix(line, "module "); ok {
			return strings.TrimSpace(ruta), nil
		}
	}

	return "", fmt.Errorf("go.mod no declara ningún módulo")
}
