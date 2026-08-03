# AGENTS.md

Instrucciones para asistentes de IA que trabajen en este repositorio.

> **El documento completo es [CLAUDE.md](CLAUDE.md).** Este archivo existe
> porque distintas herramientas buscan distintos nombres; el contenido canónico
> está allí. Aquí van los mínimos imprescindibles por si solo lees este.

---

## El proyecto en cinco líneas

API en Go con estructura impuesta, inspirada en NestJS pero sin sus mecanismos:
nada de inyección de dependencias por reflexión, nada de magia en tiempo de
ejecución. `core/` es el framework y no conoce la aplicación; `internal/` es la
aplicación y consume `core/`. Cada feature es un módulo autocontenido en
`internal/modules/`.

## Comprobación obligatoria

Ningún cambio está terminado hasta que esto pase:

```bash
make lint && make test
```

## Las cuatro reglas

1. **`core/` nunca importa `internal/`.** Si `core` necesita configuración,
   define su propio struct y `main.go` traduce.
2. **Los services nunca ven `*gorm.DB`.** Hablan con interfaces declaradas en el
   paquete que las consume.
3. **Wiring explícito.** Ningún `init()`, ningún registro global. Todo se
   construye en `internal/container/container.go`, que no se edita
   automáticamente ni se reordena.
4. **Un solo `os.Exit`, en `main()`.** Nada de `log.Fatal`.

## Convenciones

- Código e identificadores en **inglés**; comentarios, documentación y mensajes
  en **español**.
- Los comentarios explican el **porqué**, no el qué.
- Errores: siempre `core/errs`. Respuestas: siempre `core/httpx`.
- Nombres de test en español y descriptivos.

## Nunca

- Tags `json` en un modelo de dominio → usa un DTO `Response`.
- `w.WriteHeader` o `json.NewEncoder` en un handler → `httpx.*`.
- Valores del cliente concatenados en SQL, sobre todo en `ORDER BY`.
- Comprobar unicidad con un `SELECT` previo → índice único.
- `AutoMigrate` de GORM → migración SQL versionada.
- Reglas de negocio en un handler o en un repository → van en el service.

## Módulo de referencia

`internal/modules/users/` tiene todos los patrones —propiedad, roles,
conflictos, normalización, paginación— y está comentado explicando cada
decisión. Cópialo antes de inventar.

## Dónde mirar

| Documento | Para qué |
|---|---|
| [CLAUDE.md](CLAUDE.md) | **El manual completo**: recetas, trampas conocidas, estado |
| [README.md](README.md) | Qué es el proyecto y cómo funciona una petición |
| [docs/PRIMER-MODULO.md](docs/PRIMER-MODULO.md) | Crear un módulo, paso a paso |
| [docs/BITACORA.md](docs/BITACORA.md) | Por qué se decidió cada cosa |
