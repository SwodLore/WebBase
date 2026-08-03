package cli_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SwodLore/web-base/internal/cli"
)

// raizProyecto es la raíz del repositorio, dos niveles por encima de este
// paquete.
func raizProyecto(t *testing.T) string {
	t.Helper()

	dir, err := filepath.Abs("../..")
	require.NoError(t, err)
	return dir
}

// enCopia prepara un proyecto de mentira con lo mínimo que el generador lee:
// go.mod (para la ruta del módulo) y migrations/ (para la numeración).
func enCopia(t *testing.T) string {
	t.Helper()

	dir := t.TempDir()

	require.NoError(t, os.WriteFile(filepath.Join(dir, "go.mod"),
		[]byte("module example.com/app\n\ngo 1.26\n"), 0o644))

	require.NoError(t, os.MkdirAll(filepath.Join(dir, "migrations"), 0o755))
	for _, n := range []string{"000001_a.up.sql", "000002_b.up.sql"} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, "migrations", n), []byte("-- x\n"), 0o644))
	}

	return dir
}

func TestGeneraTodosLosArchivos(t *testing.T) {
	dir := enCopia(t)

	var out strings.Builder
	require.NoError(t, cli.GenerateModule(&out, "posts", cli.GenerateOptions{Root: dir}))

	esperados := []string{
		"internal/modules/posts/model.go",
		"internal/modules/posts/dto.go",
		"internal/modules/posts/repository.go",
		"internal/modules/posts/service.go",
		"internal/modules/posts/handler.go",
		"internal/modules/posts/module.go",
		"internal/modules/posts/service_test.go",
		// Continúa la numeración existente, no empieza de cero.
		"migrations/000003_create_posts_table.up.sql",
		"migrations/000003_create_posts_table.down.sql",
	}

	for _, e := range esperados {
		assert.FileExists(t, filepath.Join(dir, e))
	}
}

// El generador lee la ruta del módulo de go.mod y no la lleva fija, para que
// siga funcionando después de `make setup`.
func TestUsaLaRutaDelModuloDelProyecto(t *testing.T) {
	dir := enCopia(t)

	var out strings.Builder
	require.NoError(t, cli.GenerateModule(&out, "posts", cli.GenerateOptions{Root: dir}))

	contenido, err := os.ReadFile(filepath.Join(dir, "internal/modules/posts/repository.go"))
	require.NoError(t, err)

	assert.Contains(t, string(contenido), `"example.com/app/core/database"`)
	assert.NotContains(t, string(contenido), "SwodLore")
}

func TestDryRunNoEscribeNada(t *testing.T) {
	dir := enCopia(t)

	var out strings.Builder
	require.NoError(t, cli.GenerateModule(&out, "posts", cli.GenerateOptions{Root: dir, DryRun: true}))

	assert.Contains(t, out.String(), "internal/modules/posts/model.go")
	assert.NoDirExists(t, filepath.Join(dir, "internal/modules/posts"))
}

func TestNoSobrescribeSinForce(t *testing.T) {
	dir := enCopia(t)

	var out strings.Builder
	require.NoError(t, cli.GenerateModule(&out, "posts", cli.GenerateOptions{Root: dir}))

	err := cli.GenerateModule(&out, "posts", cli.GenerateOptions{Root: dir})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "--force")

	assert.NoError(t, cli.GenerateModule(&out, "posts", cli.GenerateOptions{Root: dir, Force: true}))
}

func TestExplicaComoCablearlo(t *testing.T) {
	dir := enCopia(t)

	var out strings.Builder
	require.NoError(t, cli.GenerateModule(&out, "posts", cli.GenerateOptions{Root: dir}))

	// El cableado es deliberadamente manual, así que el generador tiene la
	// obligación de decir exactamente qué escribir.
	texto := out.String()
	assert.Contains(t, texto, "container.go")
	assert.Contains(t, texto, "posts.NewRepository(db)")
	assert.Contains(t, texto, "posts.NewModule(posts.NewHandler(postSvc), jwt)")
}

func TestFallaSinGoMod(t *testing.T) {
	var out strings.Builder

	err := cli.GenerateModule(&out, "posts", cli.GenerateOptions{Root: t.TempDir()})

	require.Error(t, err)
	assert.Contains(t, err.Error(), "go.mod")
}

// ─── El test que de verdad importa ────────────────────────────────────────

// Genera un módulo dentro del proyecto REAL, comprueba que compila, que pasa
// vet, que está bien formateado y que sus tests pasan; y lo borra al terminar.
//
// Sin esto, el generador podría producir código roto y nadie se enteraría hasta
// que alguien lo usara. Comprobar que los archivos "existen" no vale de nada si
// su contenido no compila.
func TestLoGeneradoCompilaYPasaSusTests(t *testing.T) {
	if testing.Short() {
		t.Skip("compila el proyecto entero; se salta con -short")
	}
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("hace falta el comando go")
	}

	raiz := raizProyecto(t)
	paquete := "clitestwidgets" // improbable que choque con un módulo real

	dirModulo := filepath.Join(raiz, "internal", "modules", cli.Plural(paquete))
	t.Cleanup(func() {
		_ = os.RemoveAll(dirModulo)
		limpiarMigraciones(t, raiz, paquete)
	})

	var out strings.Builder
	require.NoError(t, cli.GenerateModule(&out, paquete, cli.GenerateOptions{Root: raiz}))

	rutaRelativa := "./internal/modules/" + cli.Plural(paquete) + "/"

	t.Run("compila", func(t *testing.T) {
		ejecutar(t, raiz, "go", "build", rutaRelativa)
	})

	t.Run("pasa vet", func(t *testing.T) {
		ejecutar(t, raiz, "go", "vet", rutaRelativa)
	})

	t.Run("está formateado", func(t *testing.T) {
		salida := ejecutar(t, raiz, "gofmt", "-l", dirModulo)
		assert.Empty(t, strings.TrimSpace(salida), "gofmt propone cambios en lo generado")
	})

	t.Run("sus tests pasan", func(t *testing.T) {
		ejecutar(t, raiz, "go", "test", rutaRelativa)
	})
}

func ejecutar(t *testing.T, dir, nombre string, args ...string) string {
	t.Helper()

	cmd := exec.Command(nombre, args...)
	cmd.Dir = dir

	salida, err := cmd.CombinedOutput()
	require.NoError(t, err, "%s %s falló:\n%s", nombre, strings.Join(args, " "), salida)

	return string(salida)
}

func limpiarMigraciones(t *testing.T, raiz, paquete string) {
	t.Helper()

	entradas, err := os.ReadDir(filepath.Join(raiz, "migrations"))
	if err != nil {
		return
	}

	for _, e := range entradas {
		if strings.Contains(e.Name(), cli.Plural(paquete)) {
			_ = os.Remove(filepath.Join(raiz, "migrations", e.Name()))
		}
	}
}
