package httpapi

// HTTP 服务：静态页面 + JSON API。前端为 webapp（React + Vite）构建产物，
// 构建后嵌入二进制并从同一服务提供，接口契约与前端保持一致。

import (
	"fmt"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/httpkit"
	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const VERSION = core.Version

// Logf 由 bootstrap 注入，httpapi 包不直接依赖 main 的日志实现。
var Logf = func(level, msg string) {}

// diagnoseStatFailure 在 os.Stat(文件) 失败时区分两种原因：
//   - 文件真的不在（父目录可列、但无此文件）
//   - 应用账号对路径上某层目录无权限（Unix 下父目录无 x 权限时，stat 子进程
//     会返回 ENOENT 伪装成"不存在"，os.IsPermission 为 false，容易被误判为 404）
//
// 做法：从父目录向上找第一个 stat 成功的目录，尝试 os.Open + Readdirnames(1)。
// 列得出 → 目录可读，文件确实不存在；列不出（EACCES）→ 权限问题。
func diagnoseStatFailure(path string) string {
	dir := filepath.Dir(path)
	for i := 0; i < 32; i++ {
		st, err := os.Stat(dir) // #nosec G703 -- dir 来自曲库索引记录的父目录，非请求可控
		if err == nil && st.IsDir() {
			f, err := os.Open(dir) // #nosec G304 G703 -- 只读探测库内路径的父目录权限，非请求可控
			if err != nil {
				return "应用账号对该目录无读取权限：" + dir
			}
			_, err = f.Readdirnames(1)
			_ = f.Close()
			if err != nil && err != io.EOF {
				return "应用账号对该目录无读取权限：" + dir
			}
			// 父目录可读但仍 stat 不到目标文件 → 文件确实不存在
			return "文件在磁盘上不存在：" + filepath.Base(path) + "（所在目录可正常读取）"
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return "路径的上级目录都无法访问，极可能是权限问题：" + path
}

// HTTP 层里的等待窗口：缓存维护长轮询、平台连通性探测、网络探测拨号，
// 以及按文件名兜底找路径的索引缓存。
const (
	coverGCStatusWait    = 20 * time.Second
	coverGCStatusPoll    = 200 * time.Millisecond
	providerProbeTimeout = 45 * time.Second
	netProbeDialTimeout  = 4 * time.Second
)

// Handler 组装整个 HTTP 面：一个 Server 实例 + 按域注册的路由 + 鉴权外壳。
// 测试可以自己 NewServer() 再换 App 里的实现，不必依赖包级全局。
func Handler(assets fs.FS) http.Handler {
	return NewServer().Routes(assets)
}

// HandlerWithManager 组装使用指定任务管理器的 HTTP 面，供生产入口与
// 后台监听/入库共用同一个 Manager。
func HandlerWithManager(assets fs.FS, m *jobs.Manager) http.Handler {
	return NewServerWithManager(m).Routes(assets)
}

// Routes 按域分组注册路由，具体 handler 见各 server_*.go。
func (s *Server) Routes(assets fs.FS) http.Handler {
	mux := http.NewServeMux()
	s.registerAuthRoutes(mux)
	s.registerSystemRoutes(mux)
	s.registerLibraryRoutes(mux)
	s.registerIntakeRoutes(mux)
	s.registerRegionRoutes(mux)
	s.registerOrganizeRoutes(mux)
	s.registerCueRoutes(mux)
	s.registerJobRoutes(mux)
	s.registerLosslessRoutes(mux)
	s.registerFixRoutes(mux)
	s.registerLyricRoutes(mux)
	s.registerMediaRoutes(mux)
	s.registerDiagRoutes(mux)
	s.registerAlbumRoutes(mux)
	s.registerAlbumEditRoutes(mux)
	maybeRegisterProfileRoutes(mux)

	// 静态资源与首页：具体逻辑在 server_static.go，这里只传依赖。
	// 静态根是 web：前端页面与打包资产都在 dist/ 下。
	// 新版主界面的成品页与 /assets/* 由 server_static.go 单独从 web/dist 取。
	sub, _ := fs.Sub(assets, "web")
	mux.HandleFunc("/", newStaticRoot(assets, sub))
	return GuardedHandler(mux)
}

type scanDiagsResponse struct {
	Items []jobs.ScanDiagBrief `json:"items"`
}

// requireGetOnly 是只读接口的统一方法守卫：GET/HEAD 放行，其它方法 405。
func requireGetOnly(w http.ResponseWriter, r *http.Request) bool {
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		return true
	}
	WriteErrC(w, 405, "method_get_only", "请用 GET", nil)
	return false
}

// scanDiagList 列出最近保留的扫描诊断快照，供设置页选择可下载的任务。
// 只返回 id、标题、时间与各分组数量，不返回完整路径；下载仍走 /api/scan/skipped。
func (s *Server) scanDiagList(r *http.Request) (httpkit.Response, error) {
	if GatewayViewer(r) {
		return httpkit.Response{}, httpkit.NewHandlerError(http.StatusForbidden, "viewer_scan_diag_denied", "只读访客不能查看扫描诊断清单", nil)
	}
	return httpkit.Response{Body: scanDiagsResponse{Items: jobs.RecentScanDiags(20)}}, nil
}

// handleScanSkipped 下载最近一次扫描的完整诊断清单。任务 summary 里的
// skipped_dirs 被截断到 200 条（避免 /api/jobs 轮询 JSON 过大），这里给全量。
// 内容包含完整的文件系统路径，因此和目录体检失败清单一样拒绝只读访客。
func (s *Server) handleScanSkipped(w http.ResponseWriter, r *http.Request) {
	if GatewayViewer(r) {
		WriteErrC(w, http.StatusForbidden, "viewer_scan_diag_denied", "只读访客不能查看扫描诊断清单", nil)
		return
	}
	if r.Method != http.MethodGet {
		WriteErrC(w, 405, "method_get_only", "请用 GET", nil)
		return
	}
	var b strings.Builder
	jobID := strings.TrimSpace(r.URL.Query().Get("job_id"))
	if jobID == "" {
		WriteErrC(w, 400, "missing_job_id", "缺少 job_id", nil)
		return
	}
	diag := jobs.LastScanDiag(jobID)
	if diag == nil {
		b.WriteString("该任务的扫描诊断清单已过期（只保留最近 30 个任务），请重新扫描后再下载。\n")
	} else if len(diag.Skipped) == 0 && len(diag.EmptyRoots) == 0 && len(diag.BadRoots) == 0 {
		b.WriteString("该任务没有读取失败的目录。\n")
	} else {
		fmt.Fprintf(&b, "扫描任务：%s（%s）\n\n", diag.Title, diag.At.Format("2006-01-02 15:04:05"))
		writeScanDiagSection(&b, "读取失败目录", diag.Skipped)
		writeScanDiagSection(&b, "可疑空根（上次有曲目、本次 0 首，旧记录已保留）", diag.EmptyRoots)
		writeScanDiagSection(&b, "不可访问的音乐根", diag.BadRoots)
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="scan-skipped.txt"`)
	w.WriteHeader(200)
	_, _ = w.Write([]byte(b.String()))
}

// writeScanDiagSection 把一个诊断分组写进纯文本下载内容；空分组直接跳过，
// 避免清单里出现只有标题、下面没有路径的空段。
func writeScanDiagSection(b *strings.Builder, title string, items []string) {
	if len(items) == 0 {
		return
	}
	fmt.Fprintf(b, "== %s（%d 个）==\n", title, len(items))
	for _, p := range items {
		b.WriteString(p)
		b.WriteString("\n")
	}
	b.WriteString("\n")
}

// gatewayLocationWriter 把应用内部产生的绝对跳转（例如 /login.html）
// 补上飞牛网关前缀，避免在 HTTPS 网关页面里跳到 NAS 根目录。
type gatewayLocationWriter struct {
	http.ResponseWriter
	prefix string
}
