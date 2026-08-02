-- Refresh tokens.
--
-- Por qué existe esta tabla, si el access token es un JWT sin estado:
--
-- Un JWT no se puede revocar. Una vez firmado, es válido hasta que caduca, y
-- nada de lo que hagas en el servidor lo invalida. Por eso el access token dura
-- 15 minutos: es la ventana máxima que un token robado sigue sirviendo.
--
-- Pero pedirle la contraseña al usuario cada 15 minutos es inaceptable. El
-- refresh token resuelve esa tensión: dura días, vive en la base de datos —así
-- que SÍ se puede revocar— y su único poder es pedir un access token nuevo.

CREATE TABLE refresh_tokens (
    id         UUID        PRIMARY KEY,
    user_id    UUID        NOT NULL REFERENCES users(id) ON DELETE CASCADE,

    -- El HASH del token, nunca el token.
    --
    -- Misma lógica que con las contraseñas: si alguien se lleva una copia de la
    -- base de datos, no debe obtener sesiones utilizables. La diferencia es que
    -- aquí usamos SHA-256 y no bcrypt, por dos razones:
    --
    --   1. Un refresh token son 256 bits aleatorios generados por nosotros, no
    --      una contraseña elegida por una persona. No hay diccionario que
    --      probar ni fuerza bruta viable, así que el coste artificial de bcrypt
    --      no protege de nada.
    --   2. Hay que BUSCAR por este valor. bcrypt usa una sal distinta en cada
    --      hash, así que el mismo token produce hashes distintos y no se puede
    --      indexar. SHA-256 es determinista y se indexa.
    token_hash TEXT        NOT NULL,

    expires_at TIMESTAMPTZ NOT NULL,

    -- NULL mientras el token sigue vivo. Se marca al rotarlo o al cerrar sesión.
    -- No se borra la fila: conservarla es lo que permite detectar que alguien
    -- reutiliza un token ya gastado, que es la señal de un robo.
    revoked_at TIMESTAMPTZ,

    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Único: dos tokens no pueden compartir hash. Además es el índice con el que se
-- busca en cada refresco, que es la operación más frecuente de esta tabla.
CREATE UNIQUE INDEX refresh_tokens_hash_key ON refresh_tokens (token_hash);

-- Para revocar de golpe todas las sesiones de un usuario: al cerrar sesión en
-- todos los dispositivos, al cambiar la contraseña, o al detectar un robo.
CREATE INDEX refresh_tokens_user_id_idx ON refresh_tokens (user_id);

-- Para la limpieza periódica de tokens caducados. Es un índice parcial: solo
-- indexa las filas que la tarea de limpieza va a mirar, así que ocupa una
-- fracción de lo que ocuparía uno completo.
CREATE INDEX refresh_tokens_expires_at_idx
    ON refresh_tokens (expires_at)
    WHERE revoked_at IS NULL;

COMMENT ON TABLE  refresh_tokens            IS 'Sesiones de larga duración; el access token es un JWT sin estado';
COMMENT ON COLUMN refresh_tokens.token_hash IS 'SHA-256 del token; el token en claro solo lo tiene el cliente';
