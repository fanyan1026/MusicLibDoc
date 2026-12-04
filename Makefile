GO ?= go
PYTHON ?= python3

.PHONY: all test vet build fpk clean

all: test build fpk

test:
	$(GO) test ./...

vet:
	$(GO) vet ./...

build:
	mkdir -p build
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 $(GO) build -trimpath -ldflags "-s -w" -o build/MusicLibDoc ./cmd/musiclibdoc

fpk: build
	$(PYTHON) tools/build_fpk.py

clean:
	rm -rf build dist
