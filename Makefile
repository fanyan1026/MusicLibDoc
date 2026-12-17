GO ?= go
NPM ?= npm
PYTHON ?= python3

.PHONY: all test vet hardcode web build fpk clean

all: test build fpk

test:
	$(GO) test -count=1 ./...

vet:
	$(GO) vet ./...

hardcode:
	$(PYTHON) tools/check_hardcode.py

# 前端源码在 webapp/src（React + Vite），产物落到 cmd/musiclibdoc/web/dist，
# 由 go:embed 打进二进制。旧的 web-src/web/native 分段前端与 tools/build_web.py 已删除。
web:
	cd webapp && $(NPM) ci && $(NPM) run build

build: web
	mkdir -p build
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 $(GO) build -trimpath -ldflags "-s -w" -o build/MusicLibDoc ./cmd/musiclibdoc

fpk: build
	$(PYTHON) tools/build_fpk.py

clean:
	rm -rf build dist
