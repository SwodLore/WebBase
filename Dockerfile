# Construcción en dos etapas.
#
# La primera necesita el compilador de Go, las dependencias y el código: cerca
# de un gigabyte. La segunda se queda solo con el binario, y la imagen final baja
# a unos pocos megabytes. Menos superficie que actualizar y menos que atacar: en
# la imagen final no hay ni siquiera un shell con el que trastear.

# ─── Etapa 1: compilar ────────────────────────────────────────────────────
FROM golang:1.26-alpine AS builder

WORKDIR /src

# go.mod y go.sum PRIMERO, y `go mod download` antes de copiar el código.
#
# Docker cachea cada instrucción y la invalida cuando cambia lo que copia. Si
# copiáramos todo de una vez, tocar una línea de un handler obligaría a
# descargar de nuevo todas las dependencias.
COPY go.mod go.sum ./
RUN go mod download

COPY . .

# CGO_ENABLED=0 produce un binario estático, sin dependencias de bibliotecas del
# sistema. Es lo que permite que la etapa final sea una imagen casi vacía.
#
# -ldflags:
#   -s -w                quitan la tabla de símbolos y la información de
#                        depuración: la imagen adelgaza bastante.
#   -X …cli.Version      inyecta la versión sin tocar el código.
#
# -trimpath borra las rutas absolutas de la máquina que compiló, que no le
# importan a nadie y delatan la estructura del sistema.
ARG VERSION=dev
RUN CGO_ENABLED=0 GOOS=linux go build \
    -trimpath \
    -ldflags="-s -w -X github.com/SwodLore/web-base/internal/cli.Version=${VERSION}" \
    -o /out/api ./cmd/api \
 && CGO_ENABLED=0 GOOS=linux go build \
    -trimpath \
    -ldflags="-s -w -X github.com/SwodLore/web-base/internal/cli.Version=${VERSION}" \
    -o /out/webbase ./cmd/webbase

# ─── Etapa 2: ejecutar ────────────────────────────────────────────────────
#
# alpine y no scratch: hace falta un sistema de ficheros mínimo para los
# certificados raíz (cualquier llamada HTTPS saliente falla sin ellos) y para la
# zona horaria. Son unos megabytes bien gastados.
FROM alpine:3.21

RUN apk add --no-cache ca-certificates tzdata \
 && adduser -D -u 10001 app

# Nunca como root.
#
# Si alguien consigue ejecutar código dentro del contenedor, la diferencia entre
# root y un usuario sin privilegios es la diferencia entre poder escapar hacia
# el host y no poder.
USER app

WORKDIR /app
COPY --from=builder /out/api /out/webbase /usr/local/bin/

# Las migraciones van EMBEBIDAS en el binario (migrations/embed.go), así que no
# hay que copiar la carpeta. Es justo lo que evita el fallo clásico de desplegar
# sin ellas.

EXPOSE 8080

# /health y no /ready: esto comprueba que el proceso está VIVO, y su fallo hace
# que Docker reinicie el contenedor. Si mirara la base de datos, un corte
# pasajero provocaría un bucle de reinicios por un fallo ajeno a la aplicación.
#
# El wget es el de busybox, que alpine ya incluye: no hace falta instalar curl.
HEALTHCHECK --interval=30s --timeout=3s --start-period=10s --retries=3 \
    CMD wget --quiet --tries=1 --spider http://localhost:8080/health || exit 1

ENTRYPOINT ["/usr/local/bin/api"]
