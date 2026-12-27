GO ?= go
NPM ?= npm
PYTHON ?= python3

# 与 CI 和文档一致的包范围；不能直接用 ./...，否则会把 node_modules 里的
# 第三方 Go 包（flatted）也扫进来，导致本地 make 自检偏离 CI 甚至卡住。
GO_PKGS ?= ./cmd/... ./internal/...

.PHONY: all test vet hardcode errkind web build fpk clean

all: test build fpk

test:
	$(GO) test -count=1 $(GO_PKGS)

vet:
	$(GO) vet $(GO_PKGS)

hardcode:
	$(PYTHON) tools/check_hardcode.py

errkind:
	$(PYTHON) tools/check_errkind.py
	$(PYTHON) -m unittest tools/test_check_errkind.py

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
