BINARY := swarmr
PREFIX ?= $(HOME)/.local/bin
VERSION ?= dev

GO ?= go

.PHONY: all build install test vet fmt clean check

all: build

## build: compile ./swarmr from the repo root
build:
	$(GO) build -trimpath -ldflags "-s -w -X swarmr/internal/cli.version=$(VERSION)" -o $(BINARY) .

## install: build and copy to $(PREFIX) (default ~/.local/bin)
install: build
	mkdir -p $(PREFIX)
	install -m 0755 $(BINARY) $(PREFIX)/$(BINARY)
	@case ":$$PATH:" in \
		*":$(PREFIX):"*) echo "installed: $(PREFIX)/$(BINARY) (on PATH)" ;; \
		*) echo "installed: $(PREFIX)/$(BINARY)"; \
		   echo "WARNING: $(PREFIX) is not on your PATH."; \
		   echo "  add to ~/.zshrc:  export PATH=\"$$HOME/.local/bin:\$$PATH\"" ;; \
	esac

## test: run the full test suite
test:
	$(GO) test ./...

## vet: static checks
vet:
	$(GO) vet ./...

## fmt: format all packages
fmt:
	$(GO) fmt ./...

## check: vet + test (run before committing)
check: vet test

clean:
	rm -f $(BINARY)
