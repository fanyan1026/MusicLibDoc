GO ?= go
PYTHON ?= python3
VERSION := $(shell sed -n 's/^version[[:space:]]*=[[:space:]]*//p' fpk/manifest | head -n1)

.PHONY: all test vet build fpk clean

all: test build fpk

test:
	$(GO) test ./...

vet:
	$(GO) vet ./...

build:
	mkdir -p build
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 $(GO) build -trimpath -ldflags "-s -w" -o build/MusicLibDoc .

fpk: build
	$(PYTHON) tools/build_fpk.py

clean:
	rm -rf build dist
