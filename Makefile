SHELL := bash
.SHELLFLAGS := -euo pipefail -c

POSTGRES_IMAGE ?= docker.io/library/postgres:17

.PHONY: build test test-ci web-check icons e2e readme-shots loadtest mail-preview fmt fmt-check check images up down logs backup restore backup-test

build:
	mkdir -p bin
	CGO_ENABLED=0 go build -o bin/lanes ./cmd/lanes

# Runs the tests against a throwaway Postgres on a random localhost port (never 5432, which
# the host uses for another database). The container is removed on success and on failure.
test:
	name=lanes-test-$$$$-$$(date +%s); \
	trap 'podman rm -f --volumes "$$name" >/dev/null 2>&1 || true' EXIT; \
	podman run -d --name "$$name" -p 127.0.0.1::5432 --tmpfs /var/lib/postgresql/data \
		-e POSTGRES_PASSWORD=test "$(POSTGRES_IMAGE)" -c fsync=off -c max_connections=300 >/dev/null; \
	ready=; \
	for _ in $$(seq 120); do \
		if podman exec "$$name" pg_isready -q -h 127.0.0.1 -U postgres; then ready=1; break; fi; \
		sleep 0.5; \
	done; \
	[ -n "$$ready" ] || { echo "postgres did not become ready within 60s" >&2; exit 1; }; \
	port=$$(podman port "$$name" 5432/tcp | sed 's/.*://'); \
	TEST_DATABASE_URL="postgres://postgres:test@127.0.0.1:$$port/postgres?sslmode=disable" \
		go test ./...

# Runs the tests against the Postgres that TEST_DATABASE_URL names (the CI service container).
# With the race detector pkg/api alone takes 9-10 minutes on a CI machine (2026-12-31, LT-155 is
# to bring it down); the timeout catches a hung test long before the job limit (6 hours).
test-ci:
	@[ -n "$${TEST_DATABASE_URL:-}" ] || { echo "TEST_DATABASE_URL is not set" >&2; exit 1; }
	go test -race -timeout 20m ./...

web/node_modules: web/package-lock.json
	cd web && npm ci --no-audit --no-fund --silent
	touch web/node_modules

# Lint, unit tests (the theme contrast guard), type check and production build of the frontend
# (the build script runs tsc first).
web-check: web/node_modules
	cd web && npm run --silent lint
	cd web && npm test --silent
	cd web && npm run --silent build

# Renders the PWA icons in web/public from docs/assets/logo.svg (needs Chrome); the PNGs are committed.
icons: web/node_modules
	node web/scripts/make-icons.mjs

# Browser smoke test (puppeteer, needs Chrome) against a throwaway stack; not part of check.
# Screenshots go to SHOTS_DIR (default ~/.cache/trello-work/e2e-shots).
e2e: web-check
	web/e2e/run.sh

# Retakes the README screenshots in docs/assets/screenshots from a seeded demo on the e2e stack.
readme-shots: web-check
	E2E_SCRIPT=readme-shots.mjs web/e2e/run.sh

# Load test at the scale target in a throwaway pod (podman, k6 image, about 12 minutes; see
# docs/load-test.md); not part of check, never touches the running app.
loadtest:
	loadtest/run.sh

# Writes every email with sample data (HTML and text) to MAIL_PREVIEW_DIR for a look in the browser.
MAIL_PREVIEW_DIR ?= $(HOME)/.cache/trello-work/mails
mail-preview:
	go run ./cmd/lanes mail-preview --dir "$(MAIL_PREVIEW_DIR)"

# Same gofumpt version as CI (.github/workflows/tests.yaml).
GOFUMPT_VERSION := v0.12.0

fmt-check:
	@files=$$(go run mvdan.cc/gofumpt@$(GOFUMPT_VERSION) -l cmd pkg); \
	if [ -n "$$files" ]; then echo "gofumpt wants changes in (run make fmt):"; echo "$$files"; exit 1; fi

fmt:
	go run mvdan.cc/gofumpt@$(GOFUMPT_VERSION) -w cmd pkg

check: fmt-check
	go vet ./...
	$(MAKE) test
	$(MAKE) web-check

images:
	version=$$(git describe --tags --always --dirty); \
	for image in server web; do \
		podman build -t localhost/lanes-$$image:latest --build-arg VERSION="$${version#v}" --build-arg COMMIT="$$(git rev-parse --short HEAD)" -f deploy/Containerfile.$$image . || exit 1; \
	done

# The server image runs as user 65532, which rootless podman maps to a sub-uid; the files
# directory has to belong to it (podman unshare runs chown inside the user namespace).
# Keep it equal to the hostPath in deploy/pod.yaml.
FILES_DIR := $(HOME)/.local/share/lanes/files

# pasta because rootless netavark cannot create veth pairs on this host ("Netlink error:
# Operation not supported").
#
# Before the new server migrates the database, an existing one is backed up (docs/operations.md);
# SKIP_BACKUP=1 make up leaves that out.
up: images
	mkdir -p "$(FILES_DIR)"
	[ -n "$${SKIP_BACKUP:-}" ] || FILES_DIR="$(FILES_DIR)" deploy/backup.sh --if-present
	podman unshare chown 65532:65532 "$(FILES_DIR)"
	podman kube play --replace --network pasta deploy/pod.yaml

# Keeps the lanes-pgdata volume (no --force).
down:
	podman kube down deploy/pod.yaml

logs:
	podman pod logs --follow --names lanes

# Backup and restore of the pod's database and file store together (docs/operations.md).
backup:
	FILES_DIR="$(FILES_DIR)" deploy/backup.sh

# make restore BACKUP=<directory made by make backup> [FORCE=1 to replace existing data]
restore:
	@[ -n "$(BACKUP)" ] || { echo "usage: make restore BACKUP=<backup directory> [FORCE=1]" >&2; exit 2; }
	FILES_DIR="$(FILES_DIR)" deploy/restore.sh $(if $(FORCE),--force) "$(BACKUP)"

# Backs up and restores between throwaway pods; needs podman and jq, not part of check.
backup-test:
	deploy/backup-test.sh
