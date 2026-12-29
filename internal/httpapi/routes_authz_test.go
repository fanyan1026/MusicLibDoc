package httpapi

// 路由授权矩阵的自动守卫。
//
// 背景：写接口的保护分三层 —— GuardedHandler 按 postOnlyAPIs 拒绝非 POST、
// RequireAuth 拒绝「只读访客 + 非 GET」、处理器自己再用 RequireWrite 兜一次
// （只有 /api/config、/api/auto-scrape、/api/login 这类「GET 读、POST 写」的
// 双方法接口需要）。
//
// 前两层都依赖 postOnlyAPIs 这张手维护的表。表里漏一条，新增的写接口就能被
// GET 触发：SameSite=Lax 的会话 Cookie 会随顶层导航发出，一封邮件里的链接
// 就能让已登录的管理员开始整理/删源。历史上真实发生过（GET /api/organize/run）。
//
// 所以这里不再抽查几个路径，而是把「每个 /api/ 路由属于哪一类」写成显式清单：
//   - postOnlyAPIs（生产代码里那份）：只接受 POST 的写接口
//   - apiDualMethodAPIs：GET 读状态、POST 写，处理器自己查方法
//   - getOnlyAPIs（生产代码里那份）：纯只读，路由层拦非 GET/HEAD
// 新增路由而不登记，测试就失败 —— 强制在改动时就回答「它能不能改曲库」。

import (
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/auditmeta"
)

// apiDualMethodAPIs 由生产路由元数据表派生：同一路径 GET 读、POST 写，
// 写分支由处理器自己检查方法。

func TestAPIRouteTableHasNoDuplicatePaths(t *testing.T) {
	seen := map[string]bool{}
	for _, meta := range apiRouteTable {
		if seen[meta.path] {
			t.Fatalf("路由元数据表重复登记：%s", meta.path)
		}
		seen[meta.path] = true
	}
	if len(postOnlyAPIs)+len(getOnlyAPIs)+len(apiDualMethodAPIs) != len(apiRouteTable) {
		t.Fatalf("派生集合与元数据表数量不一致：%d+%d+%d != %d",
			len(postOnlyAPIs), len(getOnlyAPIs), len(apiDualMethodAPIs), len(apiRouteTable))
	}
}

type apiRoute struct {
	path    string
	handler string
	// wrapped 表示注册表达式里出现了 RequireAuth（鉴权中间件）。
	wrapped bool
}

// hasRequireAuth 判断注册表达式里是否包了 RequireAuth。
func hasRequireAuth(e ast.Expr) bool {
	found := false
	ast.Inspect(e, func(n ast.Node) bool {
		if call, ok := n.(*ast.CallExpr); ok {
			if id, ok := call.Fun.(*ast.Ident); ok && id.Name == "RequireAuth" {
				found = true
				return false
			}
		}
		return true
	})
	return found
}

// parseAPIRoutes 从本包源码里取出 mux.HandleFunc 注册的 /api/ 路由。
// 用 go/parser 而不是正则：注册写法里带 RequireAuth(...) 嵌套，正则容易漏。
func parseAPIRoutes(t *testing.T) ([]apiRoute, map[string]string) {
	t.Helper()
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("读取包目录失败: %v", err)
	}
	fset := token.NewFileSet()
	var routes []apiRoute
	bodies := map[string]string{}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(filepath.Clean(name)) // #nosec G304 -- 只读本包目录下的 .go 源文件
		if err != nil {
			t.Fatalf("读取 %s 失败: %v", name, err)
		}
		f, err := parser.ParseFile(fset, name, src, 0)
		if err != nil {
			t.Fatalf("解析 %s 失败: %v", name, err)
		}
		for _, d := range f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Body == nil {
				continue
			}
			start := fset.Position(fd.Pos()).Offset
			end := fset.Position(fd.End()).Offset
			if start >= 0 && end <= len(src) && start < end {
				bodies[fd.Name.Name] = string(src[start:end])
			}
		}
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) != 2 {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || sel.Sel == nil || sel.Sel.Name != "HandleFunc" {
				return true
			}
			lit, ok := call.Args[0].(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			p, err := strconv.Unquote(lit.Value)
			if err != nil || !strings.HasPrefix(p, "/api/") {
				return true
			}
			routes = append(routes, apiRoute{path: p, handler: handlerFuncName(call.Args[1]), wrapped: hasRequireAuth(call.Args[1])})
			return true
		})
	}
	return routes, bodies
}

// handlerFuncName 从注册表达式里取出处理器函数名：
// s.handleX、RequireAuth(s.handleX)、newStaticRoot(...) 三种写法都要认。
func handlerFuncName(e ast.Expr) string {
	switch v := e.(type) {
	case *ast.SelectorExpr:
		return v.Sel.Name
	case *ast.Ident:
		return v.Name
	case *ast.CallExpr:
		for _, a := range v.Args {
			if n := handlerFuncName(a); n != "" {
				return n
			}
		}
	}
	return ""
}

// TestEveryAPIRouteIsClassified 保证路由表与三份授权清单严格对齐：
// 新增路由必须表态，删除路由必须同步删清单（否则清单里留着永远不生效的死条目）。
func TestEveryAPIRouteIsClassified(t *testing.T) {
	routes, _ := parseAPIRoutes(t)
	if len(routes) == 0 {
		t.Fatal("没有解析到任何 /api/ 路由，解析器失效了")
	}
	registered := map[string]bool{}
	for _, r := range routes {
		registered[r.path] = true
		kinds := 0
		for _, m := range []map[string]bool{postOnlyAPIs, apiDualMethodAPIs, getOnlyAPIs} {
			if m[r.path] {
				kinds++
			}
		}
		switch kinds {
		case 0:
			t.Errorf("%s（%s）没有登记授权类别：写接口进 postOnlyAPIs，GET 读 POST 写的进 apiDualMethodAPIs，纯只读进 getOnlyAPIs", r.path, r.handler)
		case 1:
		default:
			t.Errorf("%s 同时登记在多个清单里，只能属于一类", r.path)
		}
	}
	for name, m := range map[string]map[string]bool{
		"postOnlyAPIs":      postOnlyAPIs,
		"apiDualMethodAPIs": apiDualMethodAPIs,
		"getOnlyAPIs":       getOnlyAPIs,
	} {
		var stale []string
		for p := range m {
			if !registered[p] {
				stale = append(stale, p)
			}
		}
		sort.Strings(stale)
		for _, p := range stale {
			t.Errorf("%s 里登记了 %s，但路由表里已经没有这条路由（清单漂移）", name, p)
		}
	}
}

// TestDualMethodHandlersCheckMethod 双方法接口的写分支必须自己查方法：
// 它们不在 postOnlyAPIs 里，路由层不会替它们拦非 POST。
//
// 判定走 AST 而不是在源码文本里找 "r.Method"：注释、字符串、日志文案里出现这几个
// 字符都能让文本匹配通过，而真正决定分支的是「拿请求的 Method 去比较 / 做 switch」
// 这个语法结构。
func TestDualMethodHandlersCheckMethod(t *testing.T) {
	routes, _ := parseAPIRoutes(t)
	decls := parseHandlerDecls(t)
	for _, r := range routes {
		if !apiDualMethodAPIs[r.path] {
			continue
		}
		fd, ok := decls[r.handler]
		if !ok {
			t.Errorf("%s 的处理器 %s 没找到函数体", r.path, r.handler)
			continue
		}
		req := firstRequestParam(fd)
		if req == "" {
			t.Errorf("%s 的处理器 %s 没有 *http.Request 形参，无法按方法分流", r.path, r.handler)
			continue
		}
		if !hasMethodBranch(fd, req) {
			t.Errorf("%s 走 %s，但函数体里没有拿 %s.Method 做过比较或 switch：GET 会一路走到写分支",
				r.path, r.handler, req)
		}
	}
}

// parseHandlerDecls 解析本包生产代码，按函数名取 AST（含函数体）。
func parseHandlerDecls(t *testing.T) map[string]*ast.FuncDecl {
	t.Helper()
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("读取包目录失败: %v", err)
	}
	fset := token.NewFileSet()
	out := map[string]*ast.FuncDecl{}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(filepath.Clean(name)) // #nosec G304 -- 只读本包目录下的 .go 源文件
		if err != nil {
			t.Fatalf("读取 %s 失败: %v", name, err)
		}
		f, err := parser.ParseFile(fset, name, src, 0)
		if err != nil {
			t.Fatalf("解析 %s 失败: %v", name, err)
		}
		for _, d := range f.Decls {
			if fd, ok := d.(*ast.FuncDecl); ok && fd.Body != nil {
				out[fd.Name.Name] = fd
			}
		}
	}
	return out
}

// firstRequestParam 取第一个 *http.Request 形参的名字。
func firstRequestParam(fd *ast.FuncDecl) string {
	if fd.Type.Params == nil {
		return ""
	}
	for _, fld := range fd.Type.Params.List {
		star, ok := fld.Type.(*ast.StarExpr)
		if !ok {
			continue
		}
		sel, ok := star.X.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "Request" {
			continue
		}
		if pkg, ok := sel.X.(*ast.Ident); ok && pkg.Name == "http" && len(fld.Names) > 0 {
			return fld.Names[0].Name
		}
	}
	return ""
}

// hasMethodBranch 判断函数体里有没有拿 <req>.Method 做比较（== / !=）或 switch 标签。
func hasMethodBranch(fd *ast.FuncDecl, req string) bool {
	found := false
	ast.Inspect(fd.Body, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.BinaryExpr:
			if isReqMethod(x.X, req) || isReqMethod(x.Y, req) {
				found = true
			}
		case *ast.SwitchStmt:
			if x.Tag != nil && isReqMethod(x.Tag, req) {
				found = true
			}
		}
		return !found
	})
	return found
}

// isReqMethod 判断表达式是不是 <req>.Method。
func isReqMethod(e ast.Expr, req string) bool {
	sel, ok := e.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Method" {
		return false
	}
	id, ok := sel.X.(*ast.Ident)
	return ok && id.Name == req
}

// TestPostOnlyAPIsRejectEveryNonPostMethod 覆盖整张 postOnlyAPIs：
// 任何一条写接口被 GET/HEAD/PUT/DELETE/PATCH 命中，都必须在路由层就被 405 挡下。
func TestPostOnlyAPIsRejectEveryNonPostMethod(t *testing.T) {
	paths := make([]string, 0, len(postOnlyAPIs))
	for p := range postOnlyAPIs {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, method := range []string{
		http.MethodGet, http.MethodHead, http.MethodPut, http.MethodDelete, http.MethodPatch,
	} {
		for _, p := range paths {
			called := false
			h := GuardedHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { called = true }))
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(method, p, nil))
			if called || rec.Code != http.StatusMethodNotAllowed {
				t.Errorf("%s %s 应被 405 拦下，实际 code=%d called=%v", method, p, rec.Code, called)
			}
			if got := rec.Header().Get("Allow"); got != http.MethodPost {
				t.Errorf("%s %s 的 405 响应必须带 Allow: POST，实际 %q", method, p, got)
			}
		}
	}
}

// TestGetOnlyAPIsRejectNonGetMethods 覆盖整张 getOnlyAPIs：
// 纯只读接口被 POST/PUT/DELETE/PATCH/OPTIONS 命中时，必须在路由层 405 method_get_only，
// 口径与 /api/logs 的 requireGetOnly 一致；GET/HEAD 正常放行。
func TestGetOnlyAPIsRejectNonGetMethods(t *testing.T) {
	paths := make([]string, 0, len(getOnlyAPIs))
	for p := range getOnlyAPIs {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, method := range []string{
		http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch, http.MethodOptions,
	} {
		for _, p := range paths {
			called := false
			h := GuardedHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { called = true }))
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(method, p, nil))
			if called || rec.Code != http.StatusMethodNotAllowed {
				t.Errorf("%s %s 应被 405 拦下，实际 code=%d called=%v", method, p, rec.Code, called)
			}
			if got := rec.Header().Get("Allow"); got != http.MethodGet {
				t.Errorf("%s %s 的 405 响应必须带 Allow: GET，实际 %q", method, p, got)
			}
			if !strings.Contains(rec.Body.String(), "method_get_only") {
				t.Errorf("%s %s 的错误码应为 method_get_only，实际 %s", method, p, rec.Body.String())
			}
		}
	}
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		for _, p := range paths {
			called := false
			h := GuardedHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { called = true }))
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(method, p, nil))
			if !called || rec.Code != http.StatusOK {
				t.Errorf("%s %s 应放行，实际 code=%d called=%v", method, p, rec.Code, called)
			}
		}
	}
}

// TestEveryWriteRouteHasAuditAction 每个写接口都要在 auditmeta 里有具体动作码。
// 审计日志的意义是回答「谁在什么时候动过文件」；落成通用的「写操作」，
// 整理、删源、分轨这类操作在日志里就分不出彼此。
func TestEveryWriteRouteHasAuditAction(t *testing.T) {
	// 这两条不走统一写操作中间件：logout 本身不产生审计；restore-corrupt 绕过
	// RequireAuth，由处理器自己写一条带来源的 config_restore_corrupt 记录。
	exempt := map[string]bool{"/api/logout": true, "/api/config/restore-corrupt": true}
	for p := range postOnlyAPIs {
		if exempt[p] {
			continue
		}
		if a := auditmeta.ForPath(p); a.Code == "write_op" {
			t.Errorf("%s 没有具体审计动作，会落成通用「写操作」：去 internal/auditmeta/actions.go 补一条", p)
		}
	}
}

// publicAPIs 是登录前就要可达、或由处理器自己校验来源的接口。
// 其余 /api/ 路由必须包 RequireAuth：漏包等于整个鉴权层被绕过，而原来这份
// 矩阵只看「方法 + 副作用分类」，新增路由忘包鉴权是测不出来的。
var publicAPIs = map[string]bool{
	"/api/login":                  true,
	"/api/logout":                 true,
	"/api/health":                 true,
	"/api/config/restore-corrupt": true,
}

func TestEveryAPIRouteIsAuthWrapped(t *testing.T) {
	routes, _ := parseAPIRoutes(t)
	seen := map[string]bool{}
	for _, r := range routes {
		seen[r.path] = true
		if publicAPIs[r.path] {
			continue
		}
		if !r.wrapped {
			t.Errorf("%s（%s）没有包 RequireAuth：未登录/访客请求会直达处理器", r.path, r.handler)
		}
	}
	for p := range publicAPIs {
		if !seen[p] {
			t.Errorf("publicAPIs 里登记了 %s，但路由表里没有这条路由（清单漂移）", p)
		}
	}
}
