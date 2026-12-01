.PHONY: swagger swagger-check backend-format-check backend-vet backend-lint backend-architecture backend-unit-test backend-test frontend-lint frontend-test frontend-build pre-push-check check-go-version install-hooks db-migrate-create db-migrate-up db-migrate-down-one db-migrate-status cli-build cli-snapshot cli-validate-release-matrix release-publish-test release-resolve kind-up kind-load kind-smoke kind-workspace-smoke kind-reliability-smoke kind-down gke-image-build gke-control-plane-image-build gke-control-plane-image-build-test gke-public-e2e-smoke helm-schema-test helm-package-validate

CLI_VERSION ?= dev
CLI_COMMIT ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)
CLI_BUILD_DATE ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
CLI_LDFLAGS := -X github.com/radiation/coyote-ci/backend/internal/versioninfo.Version=$(CLI_VERSION) -X github.com/radiation/coyote-ci/backend/internal/versioninfo.Commit=$(CLI_COMMIT) -X github.com/radiation/coyote-ci/backend/internal/versioninfo.BuildDate=$(CLI_BUILD_DATE)

GOOSE := go run github.com/pressly/goose/v3/cmd/goose@v3.24.1
MIGRATIONS_DIR := backend/db/migrations
MIGRATE_DSN ?= postgres://coyote:coyote@localhost:5432/coyote_ci?sslmode=disable

swagger:
	cd backend && if command -v swag >/dev/null 2>&1; then \
		swag init --parseInternal -g ./cmd/server/main.go -o ./docs; \
	else \
		go run github.com/swaggo/swag/cmd/swag@v1.16.4 init --parseInternal -g ./cmd/server/main.go -o ./docs; \
	fi

swagger-check: swagger
	git diff --exit-code backend/docs

backend-format-check:
	@cd backend && fmt_out="$$(gofmt -l .)" && \
	if [ -n "$$fmt_out" ]; then \
		echo "These files need formatting:"; \
		echo "$$fmt_out"; \
		exit 1; \
	fi

backend-vet:
	cd backend && go vet ./...

backend-lint: backend-vet
	@set -e; \
	if command -v golangci-lint >/dev/null 2>&1; then \
		cd backend && golangci-lint run ./...; \
	else \
		cd backend && go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.4.0 run ./...; \
	fi

backend-architecture:
	cd backend && go test ./architecture

backend-unit-test:
	@cd backend && packages="$$(go list ./... | grep -v '/architecture$$' || true)" && \
	if [ -z "$$packages" ]; then \
		echo "No non-architecture Go packages found"; \
		exit 1; \
	fi && \
	go test $$packages

backend-test: backend-architecture backend-unit-test

cli-build:
	cd backend && go build -ldflags "$(CLI_LDFLAGS)" -o ./tmp/coyote ./cmd/coyote

release-publish-test:
	cd backend && go test ./internal/release ./internal/cli -count=1

release-resolve:
	cd backend && go run ./cmd/coyote release resolve $(if $(VERSION),--release "$(VERSION)",--channel "$(CHANNEL)") --release-source "$(RELEASE_SOURCE)" --output "$(OUTPUT)"

cli-snapshot:
	go run github.com/goreleaser/goreleaser/v2@v2.12.7 release --config .goreleaser.yml --snapshot --clean --skip=publish

kind-up:
	bash ./scripts/kind-up.sh

kind-load:
	bash ./scripts/kind-load.sh

kind-smoke:
	bash ./scripts/kind-smoke.sh

kind-workspace-smoke:
	bash ./scripts/kind-workspace-smoke.sh

kind-reliability-smoke:
	bash ./scripts/kind-reliability-smoke.sh

kind-down:
	bash ./scripts/kind-down.sh

gke-image-build:
	bash ./scripts/gke-image-build.sh

gke-control-plane-image-build:
	bash ./scripts/gke-control-plane-image-build.sh

gke-control-plane-image-build-test:
	bash ./scripts/test-gke-control-plane-image-build.sh

gke-public-e2e-smoke:
	bash ./scripts/gke-public-e2e-smoke.sh

helm-schema-test:
	bash ./scripts/helm-schema-test.sh

helm-package-validate: helm-schema-test
	bash ./scripts/test-helm-package-validate.sh

cli-validate-release-matrix:
	bash ./scripts/validate_cli_snapshot.sh .

frontend-lint:
	cd frontend && npm run lint

frontend-test:
	cd frontend && npm run test:run

frontend-build:
	cd frontend && npm run build

pre-push-check: backend-lint backend-test frontend-lint frontend-test frontend-build swagger-check

check-go-version:
	@echo "Checking Go version consistency (source of truth: backend/go.mod)..."
	@set -e; \
	mod_go=$$(awk '/^go / {print $$2; exit}' backend/go.mod); \
	pipeline_image=$$(awk '/^  image: golang:/ {sub("  image: golang:", "", $$0); print $$0; exit}' .coyote/pipeline.yml); \
	dockerfile_default=$$(grep '^ARG GO_VERSION=' backend/Dockerfile | head -1 | cut -d= -f2); \
	if [ -z "$$dockerfile_default" ]; then echo "ERROR: backend/Dockerfile must have ARG GO_VERSION=<version>" >&2; exit 1; fi; \
	if [ "$$mod_go" != "$$pipeline_image" ] || [ "$$mod_go" != "$$dockerfile_default" ]; then \
		echo "Go version mismatch: backend/go.mod=$$mod_go pipeline=$$pipeline_image Dockerfile=$$dockerfile_default" >&2; exit 1; \
	fi; \
	if [ -f go.work ]; then \
		workspace_go=$$(awk '/^go / {print $$2; exit}' go.work); \
		if [ "$$mod_go" != "$$workspace_go" ]; then echo "Go version mismatch: backend/go.mod=$$mod_go go.work=$$workspace_go" >&2; exit 1; fi; \
	fi; \
	echo "Go version consistency check passed ($$mod_go)"

install-hooks:
	git config core.hooksPath .githooks
	@echo "Git hooks installed (.githooks)"

db-migrate-create:
	@if [ -z "$(name)" ]; then echo "Usage: make db-migrate-create name=<migration_name>"; exit 1; fi
	$(GOOSE) -dir $(MIGRATIONS_DIR) create $(name) sql

db-migrate-up:
	cd backend && DATABASE_URL="$(MIGRATE_DSN)" go run ./cmd/migrate -dir "$(abspath $(MIGRATIONS_DIR))" up

db-migrate-down-one:
	cd backend && DATABASE_URL="$(MIGRATE_DSN)" go run ./cmd/migrate -dir "$(abspath $(MIGRATIONS_DIR))" down

db-migrate-status:
	cd backend && DATABASE_URL="$(MIGRATE_DSN)" go run ./cmd/migrate -dir "$(abspath $(MIGRATIONS_DIR))" status