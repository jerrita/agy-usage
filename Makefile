.PHONY: all build install test vet fmt clean

GOFLAGS := -trimpath
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)
INSTALL_DIR ?= $(HOME)/.local/bin

all: build

build:
	CGO_ENABLED=0 go build $(GOFLAGS) -ldflags="$(LDFLAGS)" -o agy-usage ./cmd/agy-usage

install: build
	install -d $(INSTALL_DIR)
	install -m 0755 agy-usage $(INSTALL_DIR)/agy-usage

test:
	go test -race ./...

vet:
	go vet ./...

fmt:
	gofmt -s -w .

clean:
	rm -f agy-usage
	rm -rf dist/
