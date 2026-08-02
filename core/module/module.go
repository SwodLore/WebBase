// Package module define el contrato que cumple cada feature de la aplicación.
package module

import "github.com/go-chi/chi/v5"

// Module es una feature capaz de montarse sola sobre un router.
//
// Es el equivalente a un @Module de NestJS, reducido a lo mínimo que Go
// necesita: un nombre para el log de arranque y un método que registra rutas.
// Todo lo demás —servicios, repositorios, dependencias— se resuelve al
// construir el módulo (fase 3, el container), no aquí. Cuando Mount se
// ejecuta, el módulo ya tiene todo lo que necesita.
//
// Fíjate en lo que NO hay: ni registro global, ni init(), ni escaneo de
// paquetes. Un módulo solo existe si alguien lo construye y lo pasa a Mount.
// Eso hace que la lista completa de features de la aplicación quepa en una
// sola pantalla de main.go.
type Module interface {
	// Name identifica al módulo en el log de arranque.
	Name() string

	// Mount registra las rutas del módulo sobre r.
	//
	// El módulo elige su propio prefijo, normalmente con r.Route("/users", …).
	// Así todo lo que hay que saber sobre users vive dentro del paquete users,
	// y no existe una tabla central de rutas que mantener en paralelo.
	Mount(r chi.Router)
}
