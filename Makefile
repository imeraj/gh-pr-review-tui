BINARY := gh-pr-review-tui
PREFIX ?= $(HOME)/.local

.PHONY: all build install test vet fmt clean

all: build

build:
	mkdir -p bin
	go build -o bin/$(BINARY) .

install: build
	install -Dm755 bin/$(BINARY) $(PREFIX)/bin/$(BINARY)

test:
	go test ./...

vet:
	go vet ./...

fmt:
	gofmt -w *.go

clean:
	rm -rf bin
