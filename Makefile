SHELL := bash
.SHELLFLAGS := -euo pipefail -c

POSTGRES_IMAGE ?= docker.io/library/postgres:17

.PHONY: build test check images up down logs

build:
	mkdir -p bin
	CGO_ENABLED=0 go build -o bin/lanes ./cmd/lanes

# Runs the tests against a throwaway Postgres on a random localhost port (never 5432, which
# the host uses for another database). The container is removed on success and on failure.
test:
	name=lanes-test-$$$$-$$(date +%s); \
	trap 'podman rm -f --volumes "$$name" >/dev/null 2>&1 || true' EXIT; \
	podman run -d --name "$$name" -p 127.0.0.1::5432 --tmpfs /var/lib/postgresql/data \
		-e POSTGRES_PASSWORD=test "$(POSTGRES_IMAGE)" -c fsync=off >/dev/null; \
	until podman exec "$$name" pg_isready -q -h 127.0.0.1 -U postgres; do sleep 0.5; done; \
	port=$$(podman port "$$name" 5432/tcp | sed 's/.*://'); \
	TEST_DATABASE_URL="postgres://postgres:test@127.0.0.1:$$port/postgres?sslmode=disable" \
		go test ./...

check:
	go vet ./...
	$(MAKE) test

images:
	podman build -t localhost/lanes-server:latest -f deploy/Containerfile.server .
	podman build -t localhost/lanes-web:latest -f deploy/Containerfile.web .

up: images
	podman kube play --replace deploy/pod.yaml

# Keeps the lanes-pgdata volume (no --force).
down:
	podman kube down deploy/pod.yaml

logs:
	podman pod logs --follow --names lanes
