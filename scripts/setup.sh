#!/usr/bin/env bash
#
# Prepara el proyecto recién clonado: renombra el módulo de Go y crea el .env.
#
#   ./scripts/setup.sh github.com/tuusuario/tuproyecto
#
# Renombrar el módulo es lo primero que hay que hacer al clonar una base como
# esta. Si no, tu proyecto se sigue llamando como el original y cada import lleva
# el nombre de otra persona.

set -euo pipefail

NUEVO="${1:-}"

if [[ -z "$NUEVO" ]]; then
  cat <<'EOF'
Uso: ./scripts/setup.sh <ruta-del-modulo>

Ejemplo:
  ./scripts/setup.sh github.com/tuusuario/tuproyecto

Renombra el módulo de Go en go.mod y en todos los imports, y crea el .env a
partir de .env.example con un JWT_SECRET generado.
EOF
  exit 1
fi

cd "$(dirname "$0")/.."

ACTUAL=$(awk '/^module /{print $2; exit}' go.mod)

if [[ -z "$ACTUAL" ]]; then
  echo "error: go.mod no declara ningún módulo" >&2
  exit 1
fi

if [[ "$ACTUAL" == "$NUEVO" ]]; then
  echo "El módulo ya se llama $NUEVO."
else
  echo "Renombrando el módulo:"
  echo "  $ACTUAL"
  echo "  -> $NUEVO"

  go mod edit -module "$NUEVO"

  # -print0 y -0 por si alguna ruta tuviera espacios.
  #
  # El sed de BSD (macOS) exige un argumento a -i y el de GNU no lo admite, así
  # que se detecta cuál hay en vez de suponerlo.
  if sed --version >/dev/null 2>&1; then
    SED_INPLACE=(-i)
  else
    SED_INPLACE=(-i '')
  fi

  find . -type f -name '*.go' -not -path './tmp/*' -print0 \
    | xargs -0 sed "${SED_INPLACE[@]}" "s|${ACTUAL}|${NUEVO}|g"

  # El Dockerfile también lleva la ruta, en el -ldflags que inyecta la versión.
  if [[ -f Dockerfile ]]; then
    sed "${SED_INPLACE[@]}" "s|${ACTUAL}|${NUEVO}|g" Dockerfile
  fi

  echo "  módulo renombrado."
fi

# ─── .env ─────────────────────────────────────────────────────────────────

if [[ -f .env ]]; then
  echo ".env ya existe; no se toca."
else
  cp .env.example .env

  # Una clave de firma propia desde el primer momento. En desarrollo la
  # aplicación generaría una temporal al arrancar, pero entonces cada reinicio
  # cerraría todas las sesiones abiertas.
  if command -v openssl >/dev/null 2>&1; then
    SECRETO=$(openssl rand -base64 32)

    if sed --version >/dev/null 2>&1; then
      sed -i "s|^JWT_SECRET=.*|JWT_SECRET=${SECRETO}|" .env
    else
      sed -i '' "s|^JWT_SECRET=.*|JWT_SECRET=${SECRETO}|" .env
    fi

    echo ".env creado con un JWT_SECRET generado."
  else
    echo ".env creado. Falta openssl: rellena JWT_SECRET a mano (mínimo 32 caracteres)."
  fi
fi

# ─── Comprobación ─────────────────────────────────────────────────────────

echo
echo "Comprobando que compila..."
go build ./...
echo "Todo en orden."

cat <<'EOF'

Siguientes pasos:

  1. Revisa el .env             (sobre todo DB_PASSWORD)
  2. make db-up                 levanta PostgreSQL, o usa el que ya tengas
  3. make test                  comprueba que todo pasa
  4. make dev                   arranca con recarga en caliente

  Tu primer administrador:
     go run ./cmd/webbase create-admin --email tu@correo.com --password ...

  Tu primer módulo:
     go run ./cmd/webbase g module posts

EOF
