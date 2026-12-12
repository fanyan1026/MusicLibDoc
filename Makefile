GO ?= go
PYTHON ?= python3

.PHONY: all test vet hardcode i18n web build fpk clean

all: test build fpk

test:
	$(GO) test -count=1 ./...

vet:
	$(GO) vet ./...

hardcode:
	$(PYTHON) tools/check_hardcode.py

i18n:
	$(PYTHON) tools/check_i18n.py

# 前端源码在 cmd/musiclibdoc/web-src/NN-*.js，运行时仍用单文件 web/app.js。
web:
	$(PYTHON) tools/build_web.py

build: web
	mkdir -p build
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 $(GO) build -trimpath -ldflags "-s -w" -o build/MusicLibDoc ./cmd/musiclibdoc

fpk: build
	$(PYTHON) tools/build_fpk.py

clean:
	rm -rf build dist
