package database

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// Base son los campos que comparten todas las entidades.
//
// Se incrusta, no se hereda —Go no tiene herencia—: un struct que declare
// `database.Base` sin nombre de campo obtiene ID, CreatedAt y UpdatedAt como si
// fueran suyos, y GORM los reconoce igual.
//
//	type User struct {
//	    database.Base
//	    Email string `gorm:"not null"`
//	}
type Base struct {
	ID        uuid.UUID `gorm:"type:uuid;primaryKey" json:"id"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// BeforeCreate genera el identificador antes de insertar.
//
// GORM llama solo a este hook si el struct lo implementa. Que el ID se genere
// en la aplicación y no en la base de datos tiene una ventaja concreta: lo
// conoces ANTES de insertar, así que puedes usarlo para construir las filas
// relacionadas de la misma transacción sin ir y volver a la base de datos.
//
// Solo lo genera si viene vacío, para no pisar un ID asignado a propósito
// (importaciones, tests con datos fijos).
func (b *Base) BeforeCreate(tx *gorm.DB) error {
	if b.ID != uuid.Nil {
		return nil
	}

	// UUID v7, no v4. La diferencia importa mucho en una clave primaria:
	//
	// Un v4 es aleatorio, así que cada inserción cae en un punto cualquiera del
	// índice B-tree. Con millones de filas eso fragmenta el índice, obliga a
	// tener sus páginas enteras en memoria y hace las inserciones cada vez más
	// lentas.
	//
	// Un v7 lleva la marca de tiempo en los bits altos, así que las inserciones
	// van casi siempre al final del índice, igual que un entero autoincremental.
	// Conservas la ventaja del UUID —generarlo sin preguntarle a nadie— sin
	// pagar la fragmentación. Como propina, ordenar por ID ordena por antigüedad.
	id, err := uuid.NewV7()
	if err != nil {
		// Solo falla si la fuente de aleatoriedad del sistema falla, que es un
		// problema mucho mayor que este insert.
		return err
	}

	b.ID = id
	return nil
}

// SoftDelete añade borrado lógico a una entidad. Es opcional a propósito.
//
//	type User struct {
//	    database.Base
//	    database.SoftDelete
//	}
//
// Incrustarlo cambia el comportamiento de TODAS las consultas de esa entidad:
// GORM les añade en silencio un "WHERE deleted_at IS NULL", y Delete pasa a ser
// un UPDATE. Es cómodo, pero es magia con consecuencias:
//
//   - Un índice UNIQUE normal sigue viendo las filas borradas, así que no
//     podrás reutilizar el correo de un usuario "eliminado". La solución es un
//     índice parcial: CREATE UNIQUE INDEX … WHERE deleted_at IS NULL.
//   - Los datos siguen ahí, lo que puede chocar con el derecho al borrado del
//     RGPD.
//
// Por eso no está en Base: se activa entidad por entidad, sabiendo lo que hace.
type SoftDelete struct {
	DeletedAt gorm.DeletedAt `gorm:"index" json:"-"`
}
