-- Tabla de usuarios. La usará el módulo de la fase 5.

CREATE TABLE users (
    id            UUID        PRIMARY KEY,
    email         TEXT        NOT NULL,
    password_hash TEXT        NOT NULL,
    name          TEXT        NOT NULL,
    role          TEXT        NOT NULL DEFAULT 'user',
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now(),

    CONSTRAINT users_email_not_blank CHECK (length(trim(email)) > 0),
    CONSTRAINT users_role_valid      CHECK (role IN ('user', 'admin'))
);

-- Unicidad sobre LOWER(email), no sobre email.
--
-- Para una persona, Ana@ejemplo.com y ana@ejemplo.com son la misma dirección;
-- para un índice normal son dos valores distintos, y podrías acabar con dos
-- cuentas que su dueño cree que son una. El índice funcional lo impide en la
-- base de datos, que es el único sitio donde una comprobación no se puede
-- saltar por una condición de carrera entre dos peticiones simultáneas.
--
-- Este índice también sirve para BUSCAR: la consulta de login debe filtrar por
-- LOWER(email) = LOWER($1) para poder usarlo.
CREATE UNIQUE INDEX users_email_key ON users (LOWER(email));

-- Los listados van ordenados por fecha descendente. Sin este índice, cada
-- página hace un recorrido completo de la tabla y una ordenación en memoria.
CREATE INDEX users_created_at_idx ON users (created_at DESC);

COMMENT ON TABLE  users            IS 'Cuentas de usuario de la aplicación';
COMMENT ON COLUMN users.password_hash IS 'Hash bcrypt; nunca la contraseña en claro';
