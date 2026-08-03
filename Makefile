# WebBase — comandos de desarrollo.
#
# `make` a secas muestra la ayuda.

.DEFAULT_GOAL := help
.PHONY: help setup dev run build install docs test test-unit test-integration test-race cover cover-html lint fmt tidy generate migrate migrate-status create-admin docker-build db-up db-down db-reset db-shell clean

# ─── Ayuda ────────────────────────────────────────────────────────────────
# Cada objetivo con un comentario ## a la derecha aparece aquí solo. Así la
# ayuda no se queda desactualizada: se genera del propio Makefile.

help: ## Muestra esta ayuda
	@grep -E '^[a-zA-Z_-]+:.*?## .*$$' $(MAKEFILE_LIST) \
		| awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-18s\033[0m %s\n", $$1, $$2}'

# ─── Empezar ──────────────────────────────────────────────────────────────

setup: ## Prepara el proyecto recién clonado: make setup MODULE=github.com/tu/proyecto
	@test -n "$(MODULE)" || (echo "Falta MODULE. Ejemplo:\n  make setup MODULE=github.com/tuusuario/tuproyecto"; exit 1)
	@./scripts/setup.sh "$(MODULE)"

# ─── Desarrollo ───────────────────────────────────────────────────────────

dev: ## Arranca con recarga en caliente (necesita air)
	air

run: ## Arranca sin recarga
	go run ./cmd/api

build: ## Compila los dos binarios en ./tmp
	go build -o ./tmp/main ./cmd/api
	go build -o ./tmp/webbase ./cmd/webbase

install: ## Instala `webbase` en el PATH
	go install ./cmd/webbase

# ─── Herramienta webbase ──────────────────────────────────────────────────
#
# Se ejecuta con `go run` para que funcione sin instalar nada.

generate: ## Genera un módulo: make generate NAME=posts
	@test -n "$(NAME)" || (echo "Falta NAME. Ejemplo:\n  make generate NAME=posts"; exit 1)
	go run ./cmd/webbase generate module "$(NAME)"

migrate: ## Aplica las migraciones pendientes
	go run ./cmd/webbase migrate up

migrate-status: ## Muestra la versión del esquema
	go run ./cmd/webbase migrate status

create-admin: ## Crea o asciende un administrador: make create-admin EMAIL=... PASSWORD=...
	@test -n "$(EMAIL)" -a -n "$(PASSWORD)" \
		|| (echo "Faltan EMAIL y PASSWORD. Ejemplo:\n  make create-admin EMAIL=jefa@ejemplo.com PASSWORD=una-contraseña"; exit 1)
	go run ./cmd/webbase create-admin --email "$(EMAIL)" --password "$(PASSWORD)"

# ─── Documentación ────────────────────────────────────────────────────────

docs: ## Regenera la especificación OpenAPI desde las anotaciones
	go tool swag init \
		--generalInfo cmd/api/main.go \
		--output docs/openapi \
		--parseDependency --parseInternal \
		--outputTypes go,json,yaml
	@echo "Listo. Arranca y abre http://localhost:8080/swagger"

docker-build: ## Construye la imagen de producción
	docker build -t webbase:latest --build-arg VERSION=$$(git describe --tags --always 2>/dev/null || echo dev) .

# ─── Tests ────────────────────────────────────────────────────────────────

test: ## Ejecuta todos los tests
	go test ./...

test-unit: ## Solo los que no necesitan base de datos
	go test -short ./core/httpx/... ./core/middleware/... ./core/token/... ./core/ratelimit/...

# TEST_DB_REQUIRED convierte "saltar por falta de Postgres" en un fallo.
# Sin ella, la suite pasaría en verde sin haber ejecutado ni uno de los tests
# que de verdad prueban el SQL.
test-integration: ## Exige base de datos: falla si no la encuentra
	TEST_DB_REQUIRED=1 go test ./...

test-race: ## Con el detector de condiciones de carrera
	TEST_DB_REQUIRED=1 go test -race ./...

cover: ## Cobertura por paquete
	TEST_DB_REQUIRED=1 go test -coverprofile=coverage.out -coverpkg=./core/...,./internal/... ./...
	@go tool cover -func=coverage.out | tail -1

cover-html: cover ## Cobertura como página web
	go tool cover -html=coverage.out -o coverage.html
	@echo "Abre coverage.html"

# ─── Calidad ──────────────────────────────────────────────────────────────

lint: ## Análisis estático
	go vet ./...
	@test -z "$$(gofmt -l ./cmd ./core ./internal ./migrations)" \
		|| (echo "Archivos sin formatear:"; gofmt -l ./cmd ./core ./internal ./migrations; exit 1)

fmt: ## Formatea el código
	gofmt -w ./cmd ./core ./internal ./migrations

tidy: ## Ordena go.mod
	go mod tidy

# ─── Base de datos ────────────────────────────────────────────────────────
#
# Estos objetivos usan docker-compose. Si ya tienes PostgreSQL instalado en la
# máquina, NO los uses: los dos escuchan en el 5432 y chocarían.

db-up: ## Levanta PostgreSQL en Docker
	docker compose up -d postgres
	@echo "Esperando a que acepte conexiones..."
	@until docker compose exec -T postgres pg_isready -U webbase >/dev/null 2>&1; do sleep 0.5; done
	@echo "Listo."

db-down: ## Para PostgreSQL
	docker compose down

db-reset: ## Borra los datos y vuelve a empezar
	docker compose down -v
	@$(MAKE) db-up

db-shell: ## Abre psql sobre la base de desarrollo
	docker compose exec postgres psql -U webbase -d webbase

clean: ## Borra binarios y artefactos
	rm -rf tmp coverage.out coverage.html
