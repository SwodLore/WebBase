// Package migrations empaqueta los archivos SQL dentro del binario.
//
// Sin esto, el contenedor de producción tendría que llevar la carpeta de .sql
// junto al ejecutable, y bastaría con olvidarla en el Dockerfile para que el
// arranque fallara en producción y no en local.
package migrations

import "embed"

// FS son las migraciones embebidas.
//
// La directiva //go:embed es una instrucción para el compilador, no un
// comentario: tiene que ir pegada a la declaración, sin línea en blanco.
//
//go:embed *.sql
var FS embed.FS
