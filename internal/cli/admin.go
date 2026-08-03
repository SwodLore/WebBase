package cli

import (
	"context"
	"flag"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/SwodLore/web-base/core/errs"
	"github.com/SwodLore/web-base/core/password"
	"github.com/SwodLore/web-base/internal/config"
	"github.com/SwodLore/web-base/internal/modules/users"
)

// CreateAdmin crea el primer administrador, o asciende a uno existente.
//
// Este comando existe porque la API, a propósito, no permite crear
// administradores: el registro público siempre asigna el rol "user", y crear
// cuentas con otro rol exige ya ser administrador. Es el huevo y la gallina, y
// no es un descuido del diseño sino su consecuencia.
//
// Alguien tiene que romper el círculo desde fuera, y ese alguien debe tener
// acceso al servidor y a las credenciales de la base de datos, no solo a la URL
// pública. De ahí que sea un comando de CLI y no un endpoint.
func CreateAdmin(out *strings.Builder, args []string, root string) error {
	fs := flag.NewFlagSet("create-admin", flag.ContinueOnError)
	fs.SetOutput(&nulo{})

	email := fs.String("email", "", "correo del administrador (obligatorio)")
	pass := fs.String("password", "", "contraseña (obligatoria)")
	nombre := fs.String("name", "Administrador", "nombre")

	if err := fs.Parse(args); err != nil {
		return fmt.Errorf("uso: webbase create-admin --email <correo> --password <contraseña> [--name <nombre>]")
	}

	if *email == "" || *pass == "" {
		return fmt.Errorf("--email y --password son obligatorios")
	}

	// La contraseña llega como argumento, lo que significa que queda en el
	// historial del shell y es visible en `ps` mientras el comando corre. Para
	// el primer administrador de un despliegue es aceptable si se cambia
	// después; para uso habitual, léela de una variable de entorno o de la
	// entrada estándar.
	if len(*pass) < 8 {
		return fmt.Errorf("la contraseña debe tener al menos 8 caracteres")
	}

	cfg, err := config.Load(filepath.Join(root, ".env"))
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	db, err := abrirBase(ctx, cfg)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()

	repo := users.NewRepository(db)
	svc := users.NewService(repo, password.Bcrypt{Cost: cfg.Security.BcryptCost})

	correo := strings.ToLower(strings.TrimSpace(*email))

	// Si ya existe, se asciende en lugar de fallar. Es lo que hace útil al
	// comando cuando alguien ya se registró por la web y hay que darle permisos.
	existente, err := svc.ByEmail(ctx, correo)
	if err == nil {
		if existente.Role == users.RoleAdmin {
			fmt.Fprintf(out, "%s ya es administrador.\n", correo)
			return nil
		}

		rol := users.RoleAdmin
		if _, err := svc.Update(ctx, existente.ID, users.UpdateRequest{Role: &rol}); err != nil {
			return fmt.Errorf("ascendiendo a %s: %w", correo, err)
		}

		fmt.Fprintf(out, "%s ascendido a administrador.\n", correo)
		fmt.Fprintf(out, "\nSu sesión actual sigue teniendo el rol antiguo dentro del token;\n"+
			"tendrá que volver a iniciar sesión.\n")
		return nil
	}

	if !errs.IsKind(err, errs.KindNotFound) {
		return err
	}

	// No existe: se crea.
	//
	// Se usa el service de users, no un INSERT directo, para que la contraseña
	// se cifre con el mismo coste y el correo se normalice igual que en
	// cualquier otra alta. Un comando que escribiera a mano en la tabla podría
	// crear un usuario que luego no puede iniciar sesión.
	creado, err := svc.Create(ctx, users.CreateRequest{
		Email:    correo,
		Name:     strings.TrimSpace(*nombre),
		Password: *pass,
		Role:     users.RoleAdmin,
	})
	if err != nil {
		return fmt.Errorf("creando el administrador: %w", err)
	}

	fmt.Fprintf(out, "Administrador creado.\n\n  id:     %s\n  correo: %s\n  nombre: %s\n",
		creado.ID, creado.Email, creado.Name)
	fmt.Fprintf(out, "\nCambia la contraseña después del primer acceso: la que acabas de\n"+
		"escribir ha quedado en el historial del shell.\n")

	return nil
}

// nulo descarta lo que flag quiera imprimir por su cuenta: los mensajes de
// error los damos nosotros, con el formato del resto del CLI.
type nulo struct{}

func (nulo) Write(p []byte) (int, error) { return len(p), nil }
