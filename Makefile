VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)
BUILD := CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)"
# Listed, not ./..., which would pick up Go files inside web/node_modules.
PKGS := ./cmd/... ./internal/... ./bench/... ./web
PLATFORMS := linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64
IMAGE ?= dailyrill
SHA256 := $(shell command -v sha256sum >/dev/null && echo sha256sum || echo shasum -a 256)
# WEB=0 leaves the web app out of what is built (a previous build stays in).
WEB ?= 1
WEB_DEPS := $(if $(filter 0,$(WEB)),,web/node_modules)
BENCH_FLAGS ?=
# The race detector leaves out SQLite, a huge package translated from C. Watching
# that too takes more than twice as long and says nothing about our own code.
RACE := -race -gcflags=modernc.org/sqlite/lib=-race=false

.DEFAULT_GOAL := build
.PHONY: build web bin run dev test test-postgres test-kubernetes check e2e bench release release-notes docker clean help

build: web bin ## Build the web app and bin/dailyrill (default)

web: $(WEB_DEPS) ## Build the web app into web/dist/app (needs Node)
ifneq ($(WEB),0)
	cd web && npm run build
endif

# Reinstalled only when the list of packages changes.
web/node_modules: web/package.json web/package-lock.json
	cd web && npm ci
	@touch $@

bin: ## Build bin/dailyrill with whatever web app is already built
	$(BUILD) -o bin/dailyrill ./cmd/dailyrill

run: build ## Build and run the server, with data in ./data
	./bin/dailyrill serve

dev: ## How to work on the server and web app together
	@echo "Terminal 1:  go run ./cmd/dailyrill          (API on :8080)"
	@echo "Terminal 2:  cd web && npm ci && npm run dev  (web app with live reload)"

test: $(WEB_DEPS) ## Go tests with the race detector, then web tests
	CGO_ENABLED=1 go test $(RACE) $(PKGS)
ifneq ($(WEB),0)
	cd web && npm run test
endif

PG_IMAGE ?= postgres:18-alpine
test-postgres: ## The tests that use a database again, on Postgres in a container
	@docker run -d --rm --name dailyrill-test-pg -e POSTGRES_PASSWORD=test -p 127.0.0.1:55433:5432 --tmpfs /var/lib/postgresql \
		$(PG_IMAGE) -c fsync=off -c max_connections=300 >/dev/null
	@trap 'docker stop dailyrill-test-pg >/dev/null' EXIT; \
	until docker exec dailyrill-test-pg pg_isready -q -h 127.0.0.1; do sleep 0.3; done; \
	DAILYRILL_TEST_POSTGRES='postgres://postgres:test@127.0.0.1:55433/postgres?sslmode=disable' go test -count=1 ./internal/store ./internal/api ./cmd/...

test-kubernetes: ## Try deploy/kubernetes on a throwaway cluster (needs docker, kubectl and kind)
	./deploy/kubernetes/test/test.sh

check: $(WEB_DEPS) ## gofmt, go vet and the web type check
	@unformatted=$$(gofmt -l cmd internal bench web/*.go); \
	if [ -n "$$unformatted" ]; then echo "gofmt needed:"; echo "$$unformatted"; exit 1; fi
	go vet $(PKGS)
ifneq ($(WEB),0)
	cd web && npm run check
endif

e2e: build ## Browser tests against the built binary
	cd web && npm run test:e2e

bench: bin ## Benchmark the binary (BENCH_FLAGS="-articles 20000")
	go run ./bench -bin bin/dailyrill $(BENCH_FLAGS)

release: web ## Binaries for all platforms and SHA256SUMS in release/
	rm -rf release
	@set -e; for p in $(PLATFORMS); do \
		os=$${p%/*}; arch=$${p#*/}; ext=; [ $$os = windows ] && ext=.exe; \
		echo "release/dailyrill-$$os-$$arch$$ext"; \
		GOOS=$$os GOARCH=$$arch $(BUILD) -o release/dailyrill-$$os-$$arch$$ext ./cmd/dailyrill; \
	done
	cd release && $(SHA256) dailyrill-* > SHA256SUMS

release-notes: ## Check that VERSION is ready to be released, and print its notes
	@v='$(VERSION)'; v=$${v#v}; \
	grep -q "/dailyrill:$$v$$" deploy/kubernetes/base/deployment.yaml || \
		{ echo "deploy/kubernetes/base/deployment.yaml does not use version $$v" >&2; exit 1; }; \
	awk -v v="$$v" ' \
		$$1 == "##" { on = $$2 == v && $$3 == "-" && $$4 ~ /^20[0-9][0-9]-[0-9][0-9]-[0-9][0-9]$$/; next } \
		on && (NF || found) { print; found = 1 } \
		END { if (!found) { print "CHANGELOG.md has no notes under \"## " v " - <date>\"" > "/dev/stderr"; exit 1 } }' CHANGELOG.md

docker: ## Build the container image (IMAGE=name)
	docker build --build-arg VERSION=$(VERSION) --build-arg WEB=$(WEB) -t $(IMAGE) .

clean: ## Remove build output (not data/)
	rm -rf bin release web/dist/app web/.svelte-kit

help: ## List targets
	@grep -E '^[a-z0-9-]+:.*##' Makefile | awk -F':.*## ' '{printf "  make %-16s %s\n", $$1, $$2}'
