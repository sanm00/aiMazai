GO ?= go
PYTHON ?= python3
VERSION ?= dev

.PHONY: build install install-dsh fmt fmt-check vet test smoke check dist

build:
	$(GO) build -trimpath -o mazai .

install:
	$(GO) install -trimpath .

install-dsh:
	sh scripts/install-dsh.sh

fmt:
	gofmt -w main.go internal

fmt-check:
	@files="$$(gofmt -l main.go internal)" || exit 1; \
	if [ -n "$$files" ]; then printf 'Run make fmt on:\n%s\n' "$$files"; exit 1; fi

vet:
	$(GO) vet ./...

test:
	node scripts/check-branding.mjs
	node --test tests/dsh.test.mjs
	$(GO) test -race ./...

smoke: build
	$(PYTHON) tests/smoke.py

check: fmt-check vet test smoke

dist:
	GO="$(GO)" sh scripts/package.sh "$(VERSION)"
