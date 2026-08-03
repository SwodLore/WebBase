package cli_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SwodLore/web-base/internal/cli"
)

func TestPlural(t *testing.T) {
	casos := map[string]string{
		"post":     "posts",
		"posts":    "posts", // ya estaba en plural
		"category": "categories",
		"day":      "days", // la y precedida de vocal no cambia
		"box":      "boxes",
		"class":    "classes",
		"dish":     "dishes",
		"batch":    "batches",
		"person":   "people", // irregular
		"child":    "children",
		"":         "",
	}

	for entrada, esperado := range casos {
		t.Run(entrada, func(t *testing.T) {
			assert.Equal(t, esperado, cli.Plural(entrada))
		})
	}
}

func TestSingular(t *testing.T) {
	casos := map[string]string{
		"posts":      "post",
		"post":       "post", // ya estaba en singular
		"categories": "category",
		"boxes":      "box",
		"classes":    "class",
		"class":      "class", // termina en s pero no es plural
		"dishes":     "dish",
		"people":     "person",
		"children":   "child",
		"":           "",
	}

	for entrada, esperado := range casos {
		t.Run(entrada, func(t *testing.T) {
			assert.Equal(t, esperado, cli.Singular(entrada))
		})
	}
}

func TestPascal(t *testing.T) {
	casos := map[string]string{
		"post":       "Post",
		"blog_post":  "BlogPost",
		"blog-post":  "BlogPost",
		"blogPost":   "BlogPost",
		"BlogPost":   "BlogPost",
		"blog post":  "BlogPost",
		"api_key_v2": "ApiKeyV2",
	}

	for entrada, esperado := range casos {
		t.Run(entrada, func(t *testing.T) {
			assert.Equal(t, esperado, cli.Pascal(entrada))
		})
	}
}

func TestCamel(t *testing.T) {
	assert.Equal(t, "blogPost", cli.Camel("blog_post"))
	assert.Equal(t, "post", cli.Camel("Post"))
	assert.Equal(t, "", cli.Camel(""))
}

func TestSnake(t *testing.T) {
	casos := map[string]string{
		"BlogPost":  "blog_post",
		"blogPost":  "blog_post",
		"blog-post": "blog_post",
		"post":      "post",

		// Una palabra entera en mayúsculas es UNA palabra, no una letra por
		// sílaba. La versión ingenua de Snake daba "p_o_s_t".
		"POST": "post",
		"API":  "api",

		// Una sigla seguida de una palabra sí se separa: la última mayúscula de
		// la sigla es la que empieza la palabra siguiente.
		"HTTPServer": "http_server",
		"APIKey":     "api_key",
	}

	for entrada, esperado := range casos {
		t.Run(entrada, func(t *testing.T) {
			assert.Equal(t, esperado, cli.Snake(entrada))
		})
	}
}

// El objetivo del archivo entero: escribas como escribas el nombre, salen los
// mismos derivados. Es lo que evita que un módulo tenga el paquete en plural y
// la tabla en singular.
func TestLosNombresSonConsistentesSeEscribaComoSeEscriba(t *testing.T) {
	for _, entrada := range []string{"post", "posts", "Post", "Posts", "POST"} {
		t.Run(entrada, func(t *testing.T) {
			d, err := cli.NewModuleData(entrada, "example.com/app")

			assert.NoError(t, err)
			assert.Equal(t, "posts", d.Package)
			assert.Equal(t, "Post", d.Type)
			assert.Equal(t, "post", d.Var)
			assert.Equal(t, "posts", d.Table)
			assert.Equal(t, "posts", d.Route)
		})
	}
}

func TestNombresCompuestos(t *testing.T) {
	d, err := cli.NewModuleData("BlogPost", "example.com/app")

	assert.NoError(t, err)
	assert.Equal(t, "blog_posts", d.Package)
	assert.Equal(t, "BlogPost", d.Type)
	assert.Equal(t, "blogPost", d.Var)
	assert.Equal(t, "blog_posts", d.Table)
	// En la URL, guiones: "blog-posts" se lee mejor que "blog_posts".
	assert.Equal(t, "blog-posts", d.Route)
}

func TestNombresRechazados(t *testing.T) {
	casos := []struct{ nombre, motivo string }{
		{"", "vacío"},
		{"   ", "solo espacios"},
		{"123posts", "empieza por número"},
		{"post!", "carácter inválido"},

		// El paquete se llamaría igual que uno de la biblioteca estándar, y
		// cualquier archivo que necesitara los dos tendría que usar un alias.
		{"error", "chocaría con el paquete errors"},
		{"string", "chocaría con el paquete strings"},
		{"byte", "chocaría con el paquete bytes"},
		{"map", "chocaría con el paquete maps de Go 1.21"},
	}

	for _, c := range casos {
		t.Run(c.motivo, func(t *testing.T) {
			_, err := cli.NewModuleData(c.nombre, "example.com/app")
			assert.Error(t, err, "debería rechazar %q", c.nombre)
		})
	}
}

// Las palabras clave de Go casi nunca son un problema, porque pluralizar las
// esquiva: "type" acaba siendo el paquete "types", que es legal.
func TestLasPalabrasClaveSeEsquivanAlPluralizar(t *testing.T) {
	for _, nombre := range []string{"type", "func", "range", "struct"} {
		t.Run(nombre, func(t *testing.T) {
			d, err := cli.NewModuleData(nombre, "example.com/app")

			require.NoError(t, err)
			assert.Equal(t, nombre+"s", d.Package)
		})
	}
}
