// Package cli implementa la herramienta de línea de comandos del proyecto.
//
// Sin librerías de terceros: un switch sobre el primer argumento y flag.FlagSet
// para las opciones de cada comando. Cobra y compañía aportan autocompletado y
// ayuda anidada, pero también un árbol de objetos y varias capas de indirección
// para lo que aquí cabe en un archivo.
//
// Todos los comandos escriben en un *strings.Builder en vez de en os.Stdout.
// No es capricho: así se pueden probar comprobando lo que devuelven, sin
// capturar la salida del proceso.
package cli

import (
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
)

// Version se sobrescribe al compilar:
//
//	go build -ldflags "-X github.com/SwodLore/web-base/internal/cli.Version=v1.2.3"
var Version = "dev"

const uso = `webbase — herramienta de la base WebBase

USO
  webbase <comando> [opciones]

COMANDOS
  generate module <nombre>    Genera un módulo completo (alias: g)
  migrate up                  Aplica las migraciones pendientes
  migrate down [n]            Revierte n migraciones (por defecto 1)
  migrate status              Muestra la versión del esquema
  migrate create <nombre>     Crea un par de migraciones vacías
  migrate force <version>     Marca una versión tras arreglar un fallo a medias
  create-admin                Crea o asciende un administrador
  version                     Muestra la versión

OPCIONES DE generate
  --dry-run    Enseña qué archivos crearía, sin escribir nada
  --force      Sobrescribe un módulo existente

EJEMPLOS
  webbase g module posts
  webbase g module posts --dry-run
  webbase migrate create add_slug_to_posts
  webbase create-admin --email jefa@ejemplo.com --password una-contraseña

Los comandos que tocan la base de datos leen la configuración del .env del
directorio actual, igual que la aplicación.
`

// Run ejecuta un comando y devuelve lo que hay que imprimir.
//
// Devolver la salida en lugar de imprimirla es lo que hace que los comandos se
// puedan probar sin trucos: un test llama a Run y comprueba la cadena.
func Run(args []string) (string, error) {
	var out strings.Builder

	if len(args) == 0 {
		return uso, nil
	}

	root, err := os.Getwd()
	if err != nil {
		return "", fmt.Errorf("no puedo determinar el directorio actual: %w", err)
	}

	switch args[0] {
	case "generate", "g":
		err = generar(&out, args[1:], root)

	case "migrate":
		err = Migrate(&out, args[1:], root)

	case "create-admin":
		err = CreateAdmin(&out, args[1:], root)

	case "version", "--version", "-v":
		fmt.Fprintf(&out, "webbase %s\n", Version)

	case "help", "--help", "-h":
		return uso, nil

	default:
		return "", fmt.Errorf("comando desconocido: %q\n\nEjecuta `webbase help` para ver los disponibles", args[0])
	}

	return out.String(), err
}

// generar despacha los subcomandos de generate.
func generar(out *strings.Builder, args []string, root string) error {
	if len(args) == 0 {
		return fmt.Errorf("uso: webbase generate module <nombre>")
	}

	if args[0] != "module" {
		return fmt.Errorf("solo se puede generar 'module', no %q", args[0])
	}

	if len(args) < 2 {
		return fmt.Errorf("falta el nombre: webbase generate module <nombre>")
	}

	opts := GenerateOptions{Root: root}
	nombre := ""

	for _, a := range args[1:] {
		switch a {
		case "--dry-run":
			opts.DryRun = true
		case "--force":
			opts.Force = true
		default:
			if strings.HasPrefix(a, "-") {
				return fmt.Errorf("opción desconocida: %q", a)
			}
			if nombre != "" {
				return fmt.Errorf("solo se puede generar un módulo por vez")
			}
			nombre = a
		}
	}

	if nombre == "" {
		return fmt.Errorf("falta el nombre: webbase generate module <nombre>")
	}

	return GenerateModule(out, nombre, opts)
}

// loggerCLI descarta la salida de las capas internas.
//
// El CLI ya informa de lo que hace con sus propios mensajes; que además
// aparezcan las líneas de "base de datos conectada" y el SQL de las migraciones
// convierte una salida clara en ruido.
func loggerCLI() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}
