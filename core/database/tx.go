package database

import (
	"context"

	"gorm.io/gorm"
)

// txKey es la clave con la que la transacción viaja en el context. Tipo privado
// y vacío, por la misma razón que en core/logger: nadie de fuera puede
// colisionar con ella.
type txKey struct{}

// withTx devuelve un context que lleva la transacción dentro.
func withTx(ctx context.Context, tx *gorm.DB) context.Context {
	return context.WithValue(ctx, txKey{}, tx)
}

// txFrom recupera la transacción del context, si la hay.
func txFrom(ctx context.Context) (*gorm.DB, bool) {
	tx, ok := ctx.Value(txKey{}).(*gorm.DB)
	return tx, ok
}

// Session devuelve la sesión de GORM que debe usar un repositorio.
//
// Este método es el corazón del diseño transaccional, y es lo que un
// repositorio debe llamar SIEMPRE en lugar de guardarse un *gorm.DB:
//
//	func (r *UserRepo) Create(ctx context.Context, u *User) error {
//	    return database.Translate(r.db.Session(ctx).Create(u).Error, "usuario")
//	}
//
// Si el context trae una transacción, devuelve la transacción; si no, la
// conexión normal. El repositorio no se entera de la diferencia, y ese es
// justo el objetivo: que un método valga igual suelto que dentro de una
// transacción, sin duplicarlo ni pasarle un parámetro extra.
//
// La alternativa habitual —que cada método reciba un *gorm.DB opcional— se
// filtra hacia arriba: el service tendría que aceptar y propagar ese parámetro,
// y acabaría conociendo GORM, que es exactamente lo que queremos evitar.
func (d *DB) Session(ctx context.Context) *gorm.DB {
	if tx, ok := txFrom(ctx); ok {
		return tx
	}
	return d.gorm.WithContext(ctx)
}

// Tx ejecuta fn dentro de una transacción.
//
// Si fn devuelve un error, se hace ROLLBACK y ese error se propaga tal cual
// (así un errs.NotFound sigue siendo un 404, no se convierte en un 500). Si
// devuelve nil, COMMIT.
//
//	err := s.tx.Tx(ctx, func(ctx context.Context) error {
//	    if err := s.accounts.Debit(ctx, from, amount); err != nil {
//	        return err
//	    }
//	    return s.accounts.Credit(ctx, to, amount)
//	})
//
// Fíjate en que fn recibe un context NUEVO: es el que lleva la transacción
// dentro. Usar el de fuera dentro de fn haría que esa llamada se ejecutara
// fuera de la transacción, en silencio y sin error. Es el fallo más fácil de
// cometer aquí, y por eso el parámetro se llama igual y tapa al de fuera.
//
// Quién llama a Tx: el SERVICE, no el repositorio. Un repositorio no sabe qué
// otras operaciones forman parte de la misma unidad de trabajo; el service sí.
func (d *DB) Tx(ctx context.Context, fn func(ctx context.Context) error) error {
	// Si ya estamos dentro de una transacción, nos unimos a ella en lugar de
	// abrir otra.
	//
	// La alternativa sería anidar con SAVEPOINT, y es una trampa: el código de
	// dentro creería que su rollback deshace "su parte", cuando en realidad la
	// transacción exterior puede confirmarse o abortarse entera después. Una
	// unidad de trabajo por petición es más fácil de razonar y es lo que casi
	// siempre se quiere.
	if _, ok := txFrom(ctx); ok {
		return fn(ctx)
	}

	return d.gorm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return fn(withTx(ctx, tx))
	})
}

// InTx indica si el context está dentro de una transacción.
//
// Sirve sobre todo para aserciones defensivas en operaciones que no deberían
// ejecutarse sueltas.
func InTx(ctx context.Context) bool {
	_, ok := txFrom(ctx)
	return ok
}
