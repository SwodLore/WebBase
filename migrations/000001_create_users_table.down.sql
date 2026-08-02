-- Deshace 000001. Los índices y constraints caen con la tabla.
--
-- Toda migración necesita su .down.sql aunque nunca lo ejecutes en producción:
-- es lo que te permite probar una migración hacia adelante y hacia atrás en
-- local antes de confiar en ella.

DROP TABLE IF EXISTS users;
