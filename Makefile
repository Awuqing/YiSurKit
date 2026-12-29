SHELL := /bin/sh
GO ?= go
NPM ?= npm
AIR ?= air
DEV_ADDR ?= 127.0.0.1:9088
DEV_DATA ?= ./data/dev
export GOWORK := off
export ANTD_NO_AUTO_REPORT := 1
export SCARF_ANALYTICS := false

.PHONY: dev watch dev-web build generate check test sdk web e2e verify

build:
	cd server && $(GO) build -mod=readonly -o bin/kit ./cmd/kit

dev-web:
	@if [ ! -x web/node_modules/.bin/vite ] || [ ! -x web/node_modules/.bin/tsc ] || [ ! -f web/node_modules/swagger-ui-dist/swagger-ui-bundle.js ]; then \
		if [ -L web/node_modules ]; then echo 'Web 依赖链接不完整，请先检查链接目标'; exit 1; fi; \
		cd web && $(NPM) ci; \
	fi
	$(MAKE) web

dev: build dev-web
	server/bin/kit serve -local -addr "$(DEV_ADDR)" -data "$(DEV_DATA)" -project . -web ./web/dist

watch: dev-web
	@mkdir -p server/bin
	$(AIR) -c .air.toml

generate:
	cd server && $(GO) run -mod=readonly ./cmd/kitgen

check:
	cd server && $(GO) run -mod=readonly ./cmd/kitgen -check
	cd server && $(GO) vet -mod=readonly ./...

test:
	cd server && $(GO) test -mod=readonly ./...

sdk:
	cd sdk/typescript && $(NPM) run build

web:
	cd web && $(NPM) run build

e2e: build web
	cd web && $(NPM) run e2e

verify: check sdk e2e
	cd server && YISURKIT_SDK_ENTRY="$(CURDIR)/sdk/typescript/dist/index.js" $(GO) test -mod=readonly -count=1 ./...

.PHONY: verify-features
verify-features: web sdk
	cd server && \
	YISURKIT_FEDERATION_TEST_WEB="$(CURDIR)/web" \
	YISURKIT_DIRECTORY_TEST_SDK="$(CURDIR)/sdk/typescript/dist/index.js" \
	YISURKIT_FACTORS_TEST_SDK="$(CURDIR)/sdk/typescript/dist/index.js" \
	YISURKIT_AUDITPLUS_TEST_WEB="$(CURDIR)/web" \
	YISURKIT_MAINTENANCE_TEST_WEB="$(CURDIR)/web" \
	YISURKIT_MESSAGES_TEST_WEB="$(CURDIR)/web" \
	YISURKIT_OPERATIONS_TEST_WEB="$(CURDIR)/web" \
	YISURKIT_WORKFLOW_TEST_WEB="$(CURDIR)/web" \
	$(GO) test -mod=readonly -count=1 -timeout 15m -v ./pkg/platform -run '^Test.*Browser$$'
