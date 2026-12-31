package httpapi

// 本文件承接 server.go 里原本内联注册的登录/凭据类 handler。
// 抽出后 Handler 只剩路由表，单函数体量与单文件都可控。

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/app"
	"github.com/fanyan1026/MusicLibDoc/internal/httpkit"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

type healthResponse struct {
	OK                   bool   `json:"ok"`
	Version              string `json:"version"`
	TokenEnabled         bool   `json:"token_enabled"`
	SetupRequired        bool   `json:"setup_required"`
	FirstSetup           bool   `json:"first_setup"`
	MustChangePassword   bool   `json:"must_change_password"`
	InitialPassword      string `json:"initial_password"`
	InitialPasswordFile  string `json:"initial_password_file"`
	SetupCodeRequired    bool   `json:"setup_code_required"`
	ConfigCorrupt        bool   `json:"config_corrupt"`
	ConfigReadFailed     bool   `json:"config_read_failed"`
	ConfigBackup         string `json:"config_backup"`
	ConfigRestoreAllowed bool   `json:"config_restore_allowed"`
	Viewer               bool   `json:"viewer"`
	GatewayAdmin         bool   `json:"gateway_admin"`
	Platform             string `json:"platform"`
	Uptime               int    `json:"uptime"`
}

type configRestoreResponse struct {
	OK           bool   `json:"ok"`
	RestoredFrom string `json:"restored_from"`
}

type configSaveResponse struct {
	OK              bool           `json:"ok"`
	RestartRequired bool           `json:"restart_required"`
	Warnings        []string       `json:"warnings"`
	Config          map[string]any `json:"config"`
}

type statusResponse struct {
	Stats   app.StatusStats     `json:"stats"`
	Running []model.JobSnapshot `json:"running"`
	Queued  []model.JobSnapshot `json:"queued"`
	Job     *model.JobSnapshot  `json:"job"`
}

var startedAt = time.Now()

func (s *Server) health(r *http.Request) (httpkit.Response, error) {
	// first_setup 只表示「还没有管理员凭据」，绝不返回设置码本身。
	cfg := store.LoadConfigSnapshot()
	hasAuth := cfg != nil && (cfg.AccessTokenHash != "" || cfg.AccessToken != "")
	configCorrupt := store.ConfigCorrupt()
	configReadFailed := store.ConfigReadFailed()
	// 配置读失败时内存可能是默认配置或旧缓存，不能向客户端宣布“首次设置”，
	// 否则页面会引导重建管理员，掩盖真实的权限/磁盘故障。
	firstSetup := !hasAuth && !configCorrupt && !configReadFailed
	mustChange := !configReadFailed && !configCorrupt && cfg != nil && cfg.MustChangePassword
	// 只有飞牛网关管理员免设置码；本机回环同样要求，防止同机低权进程或
	// SSRF 绕过 setup-code.txt 抢注管理员。
	setupCodeRequired := firstSetup && !GatewayAdmin(r)

	initialPassword := ""
	initialPasswordFile := ""
	if mustChange {
		// 初始密码文件路径也只给网关管理员/本机回环；匿名调用方只需知道
		// “是否需要改密”，不能拿到部署数据目录的绝对路径。
		if GatewayAdmin(r) || LoopbackClient(r) {
			initialPasswordFile = store.InitialPasswordPath()
		}
		// 初始密码明文仍只返回给飞牛网关管理员；本机回环 TCP 不再返回明文，
		// 避免同机非 root 进程在首次改密前直接读到管理员密码。
		if GatewayAdmin(r) {
			initialPassword = store.InitialPassword()
		}
	}
	restoreAllowed := GatewayAdmin(r) || LoopbackClient(r)
	configBackup := ""
	if configCorrupt && restoreAllowed {
		configBackup = store.ConfigRestoreCandidate()
	}
	return httpkit.Response{Body: healthResponse{OK: true, Version: VERSION,
		TokenEnabled: hasAuth, SetupRequired: firstSetup, FirstSetup: firstSetup,
		MustChangePassword: mustChange, InitialPassword: initialPassword,
		InitialPasswordFile: initialPasswordFile, SetupCodeRequired: setupCodeRequired,
		ConfigCorrupt: configCorrupt, ConfigReadFailed: configReadFailed, ConfigBackup: configBackup,
		ConfigRestoreAllowed: restoreAllowed, Viewer: GatewayViewer(r),
		GatewayAdmin: GatewayAdmin(r), Platform: "go", Uptime: int(time.Since(startedAt).Seconds())}}, nil
}

func (s *Server) configRestore(r *http.Request) (httpkit.Response, error) {
	if r.Method != "POST" {
		return httpkit.Response{}, httpkit.NewHandlerError(405, "method_post_only", "只支持 POST", nil)
	}
	if !GatewayAdmin(r) && !LoopbackClient(r) {
		return httpkit.Response{}, httpkit.NewHandlerError(http.StatusForbidden, "config_restore_admin_only", "只允许飞牛网关管理员或 NAS 本机恢复配置", nil)
	}
	// 跨站 HTML 表单不能携带 application/json；只接受 JSON 请求头可挡住
	// 其他页面借管理员/本机回环浏览器发起盲 POST（CSRF）。
	if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type"))), "application/json") {
		return httpkit.Response{}, httpkit.NewHandlerError(http.StatusUnsupportedMediaType, "json_content_type_required", "该接口只接受 application/json 请求", nil)
	}
	source := r.URL.Query().Get("source")
	restored, err := s.appSvc().Config.RestoreCorruptConfig(source, auditUserName(r))
	if err != nil {
		if errors.Is(err, app.ErrConfigNotCorrupt) {
			return httpkit.Response{}, httpkit.NewHandlerError(409, "config_restore_not_corrupt", err.Error(), nil)
		}
		return httpkit.Response{}, httpkit.HandlerErrorFrom(400, err, "config_restore_failed")
	}
	// 恢复的是整份配置：用户名/密码/鉴权方式可能都变了，旧会话必须全部作废；
	// 任务并行度等运行时配置也按新配置刷新。
	resetAllAuthSessions()
	s.manager().RefreshParallelism()
	return httpkit.Response{Body: configRestoreResponse{OK: true, RestoredFrom: restored}}, nil
}

func configReadFailedError(r *http.Request) *httpkit.HandlerError {
	params := model.NoteParams{}
	if !GatewayViewer(r) {
		detail := store.ConfigReadError()
		if cmd := store.DataDirACLResetCommand(); cmd != "" {
			hint := "如更换过运行账户或迁移过数据目录，请在管理员终端执行 " + cmd + " 后重启应用"
			if detail != "" {
				detail += "；"
			}
			detail += hint
		}
		params["detail"] = detail
	}
	return httpkit.NewHandlerError(http.StatusServiceUnavailable, "config_read_failed",
		"无法读取配置文件，请检查应用数据目录的读取权限或磁盘状态后重启应用",
		params)
}

func configCurrentResponse(r *http.Request) httpkit.Response {
	cfg := store.LoadConfigSnapshot().RawView()
	if GatewayViewer(r) {
		return httpkit.Response{Body: configForViewerInPlace(configForClientInPlace(cfg))}
	}
	return httpkit.Response{Body: configForClientInPlace(cfg)}
}

func (s *Server) config(r *http.Request) (httpkit.Response, error) {
	if store.ConfigReadFailed() {
		return httpkit.Response{}, configReadFailedError(r)
	}
	if r.Method == "GET" {
		return configCurrentResponse(r), nil
	}
	// 只开放 GET / POST：此前 PUT / DELETE / PATCH 也会落进保存分支写配置。
	if r.Method != "POST" {
		return httpkit.Response{}, httpkit.NewHandlerError(405, "method_get_post_only", "只支持 GET / POST", nil)
	}
	// 路由本身由 RequireAuth 放行只读访客，保存配置仍需再挡一次写权限：
	// 防止以后路由装配调整时访客能通过 POST 改配置（包括清空配置绕过只读）。
	if err := requireWriteError(r); err != nil {
		return httpkit.Response{}, err
	}
	body, err := readBody(r)
	if err != nil {
		return httpkit.Response{}, err
	}
	outcome, fail := s.appSvc().Config.SaveConfig(app.ConfigSaveCommand{Body: body})
	if fail != nil {
		return httpkit.Response{}, httpkit.NewHandlerError(fail.Status, fail.Code, fail.Message, fail.Params)
	}
	// jobs.max_parallel 可能随本次配置变化：由 HTTP 编排层通知任务管理器
	// 刷新上限并唤醒等待队列，避免让 store 反向依赖 jobs。
	s.manager().RefreshParallelism()
	restartRequired := configRestartRequired()
	warns := outcome.Warnings
	warns = configSaveWarnings(warns, outcome.PortChanged && outcome.PortCommitted && restartRequired)
	warns = portOverrideSaveWarnings(warns, outcome.PortChanged && outcome.PortCommitted, outcome.PortVal)
	return httpkit.Response{Body: configSaveResponse{OK: true, RestartRequired: restartRequired, Warnings: warns,
		Config: configForClientInPlace(outcome.Saved)}}, nil
}

// configSaveWarnings 仅在本次确实提交并落盘了新端口、且与当前监听不同时
// 追加“重启后生效”提示；保存其它配置或端口提交失败时不能误报端口已保存。
func configSaveWarnings(warns []string, portSaved bool) []string {
	if portSaved {
		return append(warns, "监听端口已保存，重启乐库医生后生效")
	}
	return warns
}

// configRestartRequired 判断明确保存过的端口是否与当前进程实际监听端口不同。
// 没有任何明确保存值（如 --port/PORT 启动且无 port 文件）时不提示重启。
// portOverrideSaveWarnings 在 --port 覆盖启动时解释保存端口为何不能靠同一命令重启生效。
func portOverrideSaveWarnings(warns []string, committed bool, portVal int) []string {
	if committed && cliPortOverrideActive() && portVal != runningListenPortValue() {
		return append(warns, "当前使用 --port 启动，已保存的端口需去掉 --port 后重启才会生效")
	}
	return warns
}

func configRestartRequired() bool {
	running := runningListenPortValue()
	if running <= 0 {
		return false
	}
	if cliPortOverrideActive() {
		// 当前用 --port 指定端口：按同一命令重启仍用 CLI 端口，保存的新端口
		// 不会在这次重启生效，不能给出“重启乐库医生后生效”的错误提示。
		return false
	}
	saved, ok := savedListenPort()
	return ok && running != saved
}

func (s *Server) status(r *http.Request) (httpkit.Response, error) {
	// 统计随曲库版本缓存：轮询时不再每次都在 dbRead 读锁里跑完整遍历。
	stats := s.appSvc().Catalog.StatusStats()
	running, queued := s.manager().List()
	last := s.manager().LastDoneSnapshot()
	if GatewayViewer(r) {
		// 只读访客看不到任务快照：里面可能带日志、错误详情和音乐目录的绝对路径
		// （organize 失败时会写完整目标路径），和 handleScanSkipped 的口径一致。
		running, queued, last = nil, nil, nil
	}
	// 不再把整份 config 塞进状态接口：里面有 access_token_hash、第三方 Cookie。
	return httpkit.Response{Body: statusResponse{Stats: stats, Running: running, Queued: queued, Job: last}}, nil
}

// registerSystemRoutes routes: 健康检查、配置、状态与运维类只读接口。
func (s *Server) registerSystemRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/health", httpkit.Handle(s.health))
	// 配置损坏恢复：不要求登录（配置损坏后管理员凭据也随默认配置丢失），
	// 但只允许飞牛网关管理员或本机回环调用，避免局域网任意用户覆盖配置。
	mux.HandleFunc("/api/config/restore-corrupt", httpkit.Handle(s.configRestore))
	mux.HandleFunc("/api/update", RequireAuth(httpkit.Handle(s.update)))
	mux.HandleFunc("/api/config", RequireAuth(httpkit.Handle(s.config)))
	mux.HandleFunc("/api/status", RequireAuth(httpkit.Handle(s.status)))
	mux.HandleFunc("/api/notify/test", RequireAuth(httpkit.Handle(s.notifyTest)))
	mux.HandleFunc("/api/report", RequireAuth(s.handleReport))
	mux.HandleFunc("/api/logs", RequireAuth(httpkit.Handle(s.logs)))
	mux.HandleFunc("/api/sources", RequireAuth(httpkit.Handle(s.sources)))
	// 探测会并发出网，必须 POST（顶层 postOnlyAPIs 兜底拦非 POST）。
	mux.HandleFunc("/api/sources/probe", RequireAuth(httpkit.Handle(s.sourcesProbe)))
}
