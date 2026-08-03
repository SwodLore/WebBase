package cli

import (
	"strings"
	"unicode"
)

// Este archivo deriva todos los nombres de un módulo a partir de uno solo.
//
// Escribes `webbase g module posts` y hacen falta: el paquete (posts), el tipo
// (Post), la variable (post), la tabla (posts) y la ruta (/posts). Derivarlos
// automáticamente evita que un módulo generado tenga el paquete en plural y la
// tabla en singular porque quien lo creó se despistó.
//
// ⚠️ La pluralización en inglés no tiene reglas cerradas: aquí se cubren los
// casos regulares y los irregulares más frecuentes. "person" -> "persons" en vez
// de "people". Es la misma limitación que tiene GORM, y la solución es la misma:
// si tu entidad es irregular, corrige el TableName generado.

// irregulares son los que ninguna regla acierta.
var irregulares = map[string]string{
	"person": "people",
	"child":  "children",
	"man":    "men",
	"woman":  "women",
	"foot":   "feet",
	"tooth":  "teeth",
	"mouse":  "mice",
	"goose":  "geese",
}

var irregularesInverso = func() map[string]string {
	m := make(map[string]string, len(irregulares))
	for singular, plural := range irregulares {
		m[plural] = singular
	}
	return m
}()

// Plural convierte un nombre en plural.
func Plural(s string) string {
	if s == "" {
		return s
	}

	bajo := strings.ToLower(s)
	if p, ok := irregulares[bajo]; ok {
		return p
	}
	// Ya está en plural.
	if _, ok := irregularesInverso[bajo]; ok {
		return bajo
	}

	// Se normaliza a singular ANTES de aplicar las reglas.
	//
	// Sin esto, Plural("posts") daría "postses": la regla de "termina en s"
	// se aplicaría a una palabra que ya estaba en plural. Como el comando
	// admite escribir el nombre de cualquier forma, hay que tolerarlo.
	base := Singular(bajo)

	switch {
	// category -> categories, pero day -> days (la y precedida de vocal no cambia)
	case strings.HasSuffix(base, "y") && len(base) > 1 && !esVocal(rune(base[len(base)-2])):
		return base[:len(base)-1] + "ies"

	// box -> boxes, class -> classes, dish -> dishes, batch -> batches
	case strings.HasSuffix(base, "s"), strings.HasSuffix(base, "x"),
		strings.HasSuffix(base, "z"), strings.HasSuffix(base, "ch"),
		strings.HasSuffix(base, "sh"):
		return base + "es"

	default:
		return base + "s"
	}
}

// Singular convierte un nombre en singular.
func Singular(s string) string {
	if s == "" {
		return s
	}

	bajo := strings.ToLower(s)
	if sg, ok := irregularesInverso[bajo]; ok {
		return sg
	}
	if _, ok := irregulares[bajo]; ok {
		return bajo
	}

	switch {
	case strings.HasSuffix(bajo, "ies") && len(bajo) > 3:
		return bajo[:len(bajo)-3] + "y"

	case strings.HasSuffix(bajo, "ses"), strings.HasSuffix(bajo, "xes"),
		strings.HasSuffix(bajo, "zes"), strings.HasSuffix(bajo, "ches"),
		strings.HasSuffix(bajo, "shes"):
		return bajo[:len(bajo)-2]

	// "class" no es un plural aunque acabe en s.
	case strings.HasSuffix(bajo, "ss"):
		return bajo

	case strings.HasSuffix(bajo, "s") && len(bajo) > 1:
		return bajo[:len(bajo)-1]

	default:
		return bajo
	}
}

// Pascal convierte a PascalCase: "blog_post" -> "BlogPost".
func Pascal(s string) string {
	palabras := partir(s)

	var b strings.Builder
	for _, p := range palabras {
		if p == "" {
			continue
		}
		r := []rune(p)
		b.WriteRune(unicode.ToUpper(r[0]))
		b.WriteString(string(r[1:]))
	}
	return b.String()
}

// Camel convierte a camelCase: "blog_post" -> "blogPost".
func Camel(s string) string {
	p := Pascal(s)
	if p == "" {
		return p
	}
	r := []rune(p)
	return string(unicode.ToLower(r[0])) + string(r[1:])
}

// Snake convierte a snake_case: "BlogPost" -> "blog_post".
//
// Se apoya en partir en lugar de insertar un guion bajo antes de cada mayúscula.
// La versión ingenua rompe con las palabras en mayúsculas: "POST" acabaría como
// "p_o_s_t", y de ahí el paquete se llamaría "p_o_s_ts".
func Snake(s string) string {
	return strings.Join(partir(s), "_")
}

// partir separa un identificador en palabras, venga como venga escrito.
//
// Reglas, en orden:
//
//	blog_post   los separadores explícitos (_ - espacio .) parten
//	blogPost    de minúscula a mayúscula parte
//	HTTPServer  una mayúscula seguida de minúscula parte, si venía de otra
//	            mayúscula  ->  http, server
//	POST        una secuencia entera de mayúsculas NO parte  ->  post
func partir(s string) []string {
	s = strings.NewReplacer("-", "_", " ", "_", ".", "_").Replace(s)
	runas := []rune(s)

	var (
		palabras []string
		actual   strings.Builder
	)

	cerrar := func() {
		if actual.Len() > 0 {
			palabras = append(palabras, actual.String())
			actual.Reset()
		}
	}

	for i, r := range runas {
		if r == '_' {
			cerrar()
			continue
		}

		if unicode.IsUpper(r) && actual.Len() > 0 {
			anterior := runas[i-1]

			switch {
			// blogPost -> blog | post
			case unicode.IsLower(anterior), unicode.IsDigit(anterior):
				cerrar()

			// HTTPServer -> http | server
			//
			// La mayúscula actual empieza palabra nueva solo si la SIGUIENTE es
			// minúscula: es lo que distingue la última letra de una sigla del
			// principio de la palabra que viene detrás.
			case unicode.IsUpper(anterior) && i+1 < len(runas) && unicode.IsLower(runas[i+1]):
				cerrar()
			}
		}

		actual.WriteRune(unicode.ToLower(r))
	}

	cerrar()
	return palabras
}

func esVocal(r rune) bool {
	return strings.ContainsRune("aeiou", unicode.ToLower(r))
}
