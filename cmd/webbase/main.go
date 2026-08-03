// Command webbase es la herramienta de línea de comandos del proyecto.
//
//	go install ./cmd/webbase   (o simplemente: go run ./cmd/webbase help)
package main

import (
	"fmt"
	"os"

	"github.com/SwodLore/web-base/internal/cli"
)

func main() {
	salida, err := cli.Run(os.Args[1:])

	// La salida se imprime aunque haya error: un comando que falló a mitad ya
	// ha creado archivos, y quien lo ejecuta necesita saber cuáles.
	if salida != "" {
		fmt.Print(salida)
	}

	if err != nil {
		// Los errores van a stderr para que se puedan separar de la salida útil
		// al redirigir.
		fmt.Fprintf(os.Stderr, "\nerror: %v\n", err)
		os.Exit(1)
	}
}
