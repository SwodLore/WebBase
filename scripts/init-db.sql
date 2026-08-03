-- Se ejecuta UNA VEZ, al crear el volumen de datos por primera vez.
--
-- La base de desarrollo (webbase) la crea el propio contenedor a partir de
-- POSTGRES_DB. Aquí solo hace falta la de tests.
--
-- Separadas a propósito: los tests hacen TRUNCATE al empezar, y compartir base
-- con desarrollo significaría perder tus datos cada vez que ejecutas `go test`.

CREATE DATABASE webbase_test OWNER webbase;
