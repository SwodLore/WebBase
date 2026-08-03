// Package httpx traduce entre HTTP y el dominio: decodifica peticiones, valida
// su contenido y escribe respuestas con una forma consistente.
//
// A partir de aquí, ningún handler vuelve a llamar a w.WriteHeader ni a
// json.NewEncoder a mano.
package httpx

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"

	chimw "github.com/go-chi/chi/v5/middleware"

	"github.com/SwodLore/web-base/core/errs"
	"github.com/SwodLore/web-base/core/logger"
)

// Forma de las respuestas de esta API:
//
//	éxito       → el recurso, tal cual:      {"id":"…","email":"…"}
//	lista       → datos y metadatos:         {"data":[…],"meta":{…}}
//	error       → siempre bajo "error":      {"error":{"code":"…","message":"…"}}
//
// El éxito va sin envoltorio porque es lo que espera cualquier cliente
// generado a partir de un OpenAPI, y ahorra un nivel de anidamiento en el
// frontend. El error sí lo lleva para que un cliente pueda distinguir un fallo
// mirando una sola clave, sin depender del status.

// JSON escribe v como JSON con el status indicado.
func JSON(w http.ResponseWriter, status int, v any) {
	// Serializamos a un buffer ANTES de tocar la respuesta. Si escribiéramos
	// directamente sobre w y el encoder fallara a mitad (un canal, un
	// json.Marshaler que devuelve error), el cliente ya habría recibido un 200
	// con medio JSON y no habría forma de retractarse: la cabecera ya salió.
	var buf bytes.Buffer
	if err := json.NewEncoder(&buf).Encode(v); err != nil {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":{"code":"internal_error","message":"error interno del servidor"}}`))
		return
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(buf.Bytes())
}

// OK responde 200 con v.
func OK(w http.ResponseWriter, v any) { JSON(w, http.StatusOK, v) }

// Created responde 201 con v.
func Created(w http.ResponseWriter, v any) { JSON(w, http.StatusCreated, v) }

// NoContent responde 204 sin cuerpo. Es la respuesta correcta a un DELETE.
func NoContent(w http.ResponseWriter) { w.WriteHeader(http.StatusNoContent) }

// ErrorBody es la forma en el cable de CUALQUIER error de la API.
//
// Es pública para que swaggo pueda documentarla: al ser la misma para todos los
// errores, basta con declararla una vez y referenciarla desde cada endpoint.
type ErrorBody struct {
	Error ErrorPayload `json:"error"`
}

// ErrorPayload es el contenido del error.
type ErrorPayload struct {
	// Code es un identificador estable, pensado para que el cliente haga switch
	// sobre él. No cambia aunque se reescriba el mensaje.
	Code string `json:"code" example:"not_found"`

	// Message es el texto legible por una persona.
	Message string `json:"message" example:"usuario no encontrado"`

	// Fields solo viene en los errores de validación (422).
	Fields []errs.Field `json:"fields,omitempty"`

	// RequestID permite encontrar la traza exacta de este error en los logs.
	RequestID string `json:"request_id,omitempty"`
}

// Error traduce cualquier error a una respuesta HTTP.
//
// Es el único punto de la aplicación que hace esta traducción. Un handler
// escribe `httpx.Error(w, r, err)` y se desentiende: si el error viene de
// errs, sale con su status y su mensaje; si viene de cualquier otro sitio, sale
// como un 500 genérico y el original va al log.
//
// El request_id viaja en el cuerpo a propósito: es lo que permite que un
// usuario te reporte "me salió este error" y tú encuentres la traza exacta.
func Error(w http.ResponseWriter, r *http.Request, err error) {
	e := errs.From(err)
	if e == nil {
		return
	}

	status := e.Kind.Status()
	reqID := chimw.GetReqID(r.Context())

	// Solo registramos aquí los 5xx, y solo porque su causa se pierde si no.
	// Los 4xx ya quedan en la línea que escribe el RequestLogger: son
	// respuestas normales de una API, no incidencias que investigar.
	if status >= http.StatusInternalServerError {
		attrs := []any{slog.String("code", e.Code)}
		if cause := e.Cause(); cause != nil {
			attrs = append(attrs, slog.Any("cause", cause))
		}
		logger.From(r.Context()).Error(e.Message, attrs...)
	}

	JSON(w, status, ErrorBody{Error: ErrorPayload{
		Code:      e.Code,
		Message:   e.Message,
		Fields:    e.Fields,
		RequestID: reqID,
	}})
}

// Meta son los metadatos de paginación de una lista.
type Meta struct {
	Page       int   `json:"page"`
	PerPage    int   `json:"per_page"`
	Total      int64 `json:"total"`
	TotalPages int   `json:"total_pages"`
}

// List es una página de resultados junto con sus metadatos.
type List[T any] struct {
	Data []T  `json:"data"`
	Meta Meta `json:"meta"`
}

// Paginated responde 200 con una página de resultados.
//
// Normaliza items a una lista vacía cuando es nil: en JSON, un slice nil se
// serializa como null, y un frontend que hace data.map(…) sobre null revienta.
func Paginated[T any](w http.ResponseWriter, items []T, p Pagination, total int64) {
	if items == nil {
		items = []T{}
	}

	totalPages := 0
	if p.PerPage > 0 {
		totalPages = int((total + int64(p.PerPage) - 1) / int64(p.PerPage))
	}

	OK(w, List[T]{
		Data: items,
		Meta: Meta{
			Page:       p.Page,
			PerPage:    p.PerPage,
			Total:      total,
			TotalPages: totalPages,
		},
	})
}
