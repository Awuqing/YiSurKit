SHELL := /bin/sh
GO ?= go
NPM ?= npm
export GOWORK := off
export ANTD_NO_AUTO_REPORT := 1

.PHONY: dev build generate check test sdk web e2e verify

build:
	cd server && $(GO) build -mod=readonly -o bin/kit ./cmd/kit

dev: build web
	server/bin/kit serve -local -data ./data/dev -project . -web ./web/dist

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
