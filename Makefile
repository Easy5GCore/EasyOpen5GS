# Release builds are tagged vX.Y.Z; match only those so other tags never name a build.
VERSION ?= $(shell git describe --tags --match 'v*' --always --dirty 2>/dev/null || echo dev)
COMMIT  ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)
LDFLAGS := -s -w -X github.com/Easy5GCore/EasyOpen5GS/internal/version.Version=$(VERSION) -X github.com/Easy5GCore/EasyOpen5GS/internal/version.Commit=$(COMMIT)
GOFLAGS := -trimpath
BINS    := easyopen5gs-api easyopen5gs-agent easyopen5gsctl

.PHONY: all build web go vet lint test openapi catalog clean dist

all: build

build: web go

go:
	@mkdir -p bin
	@for b in $(BINS); do CGO_ENABLED=0 go build $(GOFLAGS) -ldflags '$(LDFLAGS)' -o bin/$$b ./cmd/$$b || exit 1; done

web:
	@if [ -f web/package.json ]; then cd web && npm ci && npm run build; fi

vet:
	go vet ./...

lint: vet
	@command -v staticcheck >/dev/null && staticcheck ./... || echo "staticcheck not installed; skipped"

test:
	go test ./...
	scripts/test-install-answers.sh

# openapi regenerates the API spec and the web client's types from the
# handlers (run after any API change).
openapi:
	go run ./cmd/easyopen5gs-api -openapi > api/openapi.json
	cd web && npm run gen:api

# catalog regenerates the settings catalogs (internal/catalog/data) and the
# parser key list the coverage test checks. OPEN5GS_SRC is a checkout of
# the Globex5GS source the appliance installs (read as data, never built);
# without it the pinned upstream Open5GS release is downloaded instead.
# Downloads are cached in CATALOG_CACHE.
OPEN5GS_SRC   ?=
CATALOG_CACHE ?= $(HOME)/.cache/easyopen5gs-catalog-gen
catalog:
	go run ./cmd/catalog-gen -cache $(CATALOG_CACHE) $(if $(OPEN5GS_SRC),-open5gs-src $(OPEN5GS_SRC))
	go test ./internal/catalog

# dist builds the release tarball: extract it on the target and run
# sudo ./install.sh.
DIST := dist/easyopen5gs-$(VERSION)-linux-amd64
dist: build
	rm -rf $(DIST) $(DIST).tar.gz
	mkdir -p $(DIST)/bin $(DIST)/packaging/frr $(DIST)/packaging/coredump
	cp $(addprefix bin/,$(BINS)) $(DIST)/bin/
	cp -r packaging/systemd packaging/etc packaging/sql $(DIST)/packaging/
	install -m 0755 packaging/frr/install-frr.sh $(DIST)/packaging/frr/
	install -D -m 0755 packaging/bind/install-bind.sh $(DIST)/packaging/bind/install-bind.sh
	install -m 0755 packaging/coredump/setup-coredump.sh $(DIST)/packaging/coredump/
	install -m 0755 packaging/answers.sh $(DIST)/packaging/answers.sh
	cp -r packaging/open5gs $(DIST)/packaging/
	chmod 0755 $(DIST)/packaging/open5gs/install-open5gs.sh $(DIST)/packaging/open5gs/dns-ready $(DIST)/packaging/open5gs/mongo-ready $(DIST)/packaging/open5gs/diameter-cert
	cp -r packaging/observability $(DIST)/packaging/
	mkdir -p $(DIST)/packaging/observability/dashboards
	cp internal/observability/dashboards/*.json $(DIST)/packaging/observability/dashboards/
	install -m 0755 packaging/install.sh $(DIST)/install.sh
	echo $(VERSION) > $(DIST)/VERSION
	tar -C dist -czf $(DIST).tar.gz $(notdir $(DIST))
	rm -rf $(DIST)
	@echo $(DIST).tar.gz

clean:
	rm -rf bin dist
