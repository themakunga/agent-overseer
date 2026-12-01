GO ?= go
GOLANGCI_LINT ?= golangci-lint
PREFIX ?= $(HOME)/.local
BINDIR ?= $(PREFIX)/bin
BINARY := agent-overseer
PACKAGE := ./cmd/agent-overseer

.DEFAULT_GOAL := help

.PHONY: help all build install uninstall test race lint fmt vet clean

help:
	@printf '%s\n' \
		'Agent Overseer targets:' \
		'  make build      Build the local binary' \
		'  make install    Install to ~/.local/bin (PREFIX and BINDIR are configurable)' \
		'  make uninstall  Remove the installed binary' \
		'  make test       Run tests' \
		'  make race       Run tests with the race detector' \
		'  make lint       Run golangci-lint' \
		'  make fmt        Format Go code' \
		'  make vet        Run go vet' \
		'  make clean      Remove the local binary' \
		'  make all        Build the local binary'

all: build

build:
	$(GO) build -o $(BINARY) $(PACKAGE)

install: build
	install -d "$(DESTDIR)$(BINDIR)"
	install -m 755 $(BINARY) "$(DESTDIR)$(BINDIR)/$(BINARY)"

uninstall:
	rm -f "$(DESTDIR)$(BINDIR)/$(BINARY)"

test:
	$(GO) test ./...

race:
	$(GO) test -race ./...

lint:
	$(GOLANGCI_LINT) run ./...

fmt:
	$(GO) fmt ./...

vet:
	$(GO) vet ./...

clean:
	rm -f $(BINARY)
