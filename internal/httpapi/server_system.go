package httpapi

// 本文件承接 server.go 里原本内联注册的登录/凭据类 handler。
// 抽出后 Handler 只剩路由表，单函数体量与单文件都可控。

import (
	"fmt"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/atomicfs"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/httpkit"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// portConfigMu 串行化「端口临时文件预检 → 保存配置 → 端口原子提交」整段，
// 避免两个管理员/两个标签页并发保存时，后一个请求的端口值覆盖前一个的临时文件、
// 或互相 rename 导致端口值与已落盘配置不一致。
var portConfigMu sync.Mutex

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
	Stats   LibraryStats        `json:"stats"`
	Running []model.JobSnapshot `json:"running"`
	Queued  []model.JobSnapshot `json:"queued"`
	Job     *model.JobSnapshot  `json:"job"`
}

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
	if !store.ConfigCorrupt() {
		return httpkit.Response{}, httpkit.NewHandlerError(409, "config_restore_not_corrupt", "配置当前不处于损坏状态，无需恢复", nil)
	}
	source := r.URL.Query().Get("source")
	restored, err := store.RestoreConfigBackup(source)
	if err != nil {
		return httpkit.Response{}, httpkit.HandlerErrorFrom(400, err, "config_restore_failed")
	}
	// 这条路由绕过 RequireAuth，不经过统一写操作审计中间件；恢复配置属于
	// 敏感操作，成功时必须自己补一条，否则账本里看不到谁在什么时候恢复过。
	if err := store.AppendAudit("恢复损坏配置", "config_restore_corrupt", restored, auditUserName(r), http.StatusOK, "source="+source); err != nil {
		Logf("WARN", "Failed to write the operation audit log: "+err.Error())
	}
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
	cfg := store.LoadConfig()
	if GatewayViewer(r) {
		return httpkit.Response{Body: configForViewer(cfg)}
	}
	return httpkit.Response{Body: configForClient(cfg)}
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
	if err := configValidateMusicDirs(body); err != nil {
		return httpkit.Response{}, err
	}
	patch := store.SanitizeConfigPatch(body)
	portChanged, portVal, err := configParsePort(body)
	if err != nil {
		return httpkit.Response{}, err
	}
	if len(patch) == 0 && !portChanged {
		return httpkit.Response{}, httpkit.NewHandlerError(400, "config_nothing_to_save", "没有可保存的设置", nil)
	}
	oldCfg := store.LoadConfig()
	// 端口先写唯一临时文件预检可写性：目录只读/磁盘满/权限不足时，在配置落盘之前
	// 就失败，避免「配置已保存、端口文件没更新」的半截状态。配置保存成功后再把
	// 临时文件原子 rename 提交；配置保存失败则清掉临时文件，不留半截端口。
	portCommitted, warns, err := saveConfigPatch(patch, portChanged, portVal)
	if err != nil {
		return httpkit.Response{}, err
	}
	restartRequired := configRestartRequired()
	warns = configSaveWarnings(warns, portChanged && portCommitted && restartRequired)
	warns = portOverrideSaveWarnings(warns, portChanged && portCommitted, portVal)
	warns = append(warns, newBroadMusicDirWarnings(body, oldCfg)...)
	return httpkit.Response{Body: configSaveResponse{OK: true, RestartRequired: restartRequired, Warnings: warns,
		Config: configForClient(store.LoadConfig())}}, nil
}

// broadPoolRootTarget 返回路径对应的 fnOS 整池挂载根：支持字面 /volN，
// 也支持软链别名解析到 /volN；解析函数可在测试中替换以覆盖跨平台场景。
func broadPoolRootTarget(p string, resolve func(string) (string, error)) (string, bool) {
	p = strings.TrimSpace(p)
	if p == "" {
		return "", false
	}
	if store.IsFnOSPoolRoot(p) {
		return path.Clean(p), true
	}
	if (!filepath.IsAbs(p) && !strings.HasPrefix(p, "/")) || resolve == nil {
		return "", false
	}
	real, err := resolve(filepath.Clean(p))
	if err != nil {
		return "", false
	}
	target := path.Clean(filepath.ToSlash(real))
	if !store.IsFnOSPoolRoot(target) {
		return "", false
	}
	return target, true
}

type broadMusicWarning struct {
	key  string
	text string
}

// broadMusicDirWarningItems 覆盖 music_dirs 与 allowed_symlink_dirs，按字段+路径去重。
func broadMusicDirWarningItems(body RequestBody) []broadMusicWarning {
	var out []broadMusicWarning
	for _, f := range []struct{ field, label string }{
		{"music_dirs", "音乐目录"},
		{"allowed_symlink_dirs", "软链白名单目录"},
	} {
		v, ok := body[f.field]
		if !ok {
			continue
		}
		seen := map[string]bool{}
		for _, raw := range core.ParseStringList(v) {
			p := strings.TrimSpace(raw)
			if p == "" {
				continue
			}
			target, broad := broadPoolRootTarget(p, filepath.EvalSymlinks)
			if !broad {
				continue
			}
			key := f.field + "\x00" + filepath.Clean(p)
			if seen[key] {
				continue
			}
			seen[key] = true
			if f.field == "music_dirs" {
				if target == path.Clean(p) {
					out = append(out, broadMusicWarning{key: key,
						text: "音乐目录 " + p + " 是 fnOS 存储池挂载根，扫描/整理可能覆盖整个存储池；建议改填其中的音乐子目录"})
				} else {
					out = append(out, broadMusicWarning{key: key,
						text: "音乐目录 " + p + " 指向 fnOS 存储池挂载根 " + target + "，扫描/整理可能覆盖整个存储池；建议改填其中的音乐子目录"})
				}
				continue
			}
			if target == path.Clean(p) {
				out = append(out, broadMusicWarning{key: key,
					text: "软链白名单目录 " + p + " 是 fnOS 存储池挂载根，可能放行整个存储池；建议改填其中的音乐子目录"})
			} else {
				out = append(out, broadMusicWarning{key: key,
					text: "软链白名单目录 " + p + " 指向 fnOS 存储池挂载根 " + target + "，可能放行整个存储池；建议改填其中的音乐子目录"})
			}
		}
	}
	return out
}

// broadMusicDirWarnings 对 fnOS 整池挂载根（/volN，及指向它的软链别名）给出
// 非阻塞告警：普通挂载点仍允许作为音乐根，但整池根覆盖入库/改名/删源可能
// 触及池内其它应用数据。自动授权路径已在 AuthorizedPaths 拒绝池根。
func broadMusicDirWarnings(body RequestBody) []string {
	items := broadMusicDirWarningItems(body)
	if len(items) == 0 {
		return nil
	}
	out := make([]string, 0, len(items))
	for _, it := range items {
		out = append(out, it.text)
	}
	return out
}

// newBroadMusicDirWarnings 只提示相对当前配置新增的宽根，避免未改动的历史
// /volN 在每次保存无关设置时重复告警。
func newBroadMusicDirWarnings(body RequestBody, current store.Obj) []string {
	items := broadMusicDirWarningItems(body)
	if len(items) == 0 {
		return nil
	}
	old := map[string]bool{}
	for _, field := range []string{"music_dirs", "allowed_symlink_dirs"} {
		for _, raw := range core.ParseStringList(current[field]) {
			p := strings.TrimSpace(raw)
			if p == "" {
				continue
			}
			old[field+"\x00"+filepath.Clean(p)] = true
		}
	}
	var out []string
	for _, it := range items {
		if !old[it.key] {
			out = append(out, it.text)
		}
	}
	return out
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

// saveConfigPatch 保存配置补丁；端口有变更时，先在唯一临时文件预检可写性、配置落盘
// 成功后再原子提交端口。整段在 portConfigMu 内串行，并发保存不会共用/覆盖临时文件，
// 也不会出现端口值与已落盘配置不一致。失败返回结构化错误。
// portCommitted 表示端口临时文件是否已成功 rename 提交，供上层决定是否追加重启提示。
func saveConfigPatch(patch map[string]any, portChanged bool, portVal int) (portCommitted bool, warns []string, err error) {
	if !portChanged {
		warns, err = configApplyPatch(patch)
		return false, warns, err
	}
	portConfigMu.Lock()
	defer portConfigMu.Unlock()
	tmp, err := configStagePort(portVal)
	if err != nil {
		return false, nil, httpkit.NewHandlerError(500, "port_write_failed", "端口写入失败："+err.Error(), model.NoteParams{"detail": err.Error()})
	}
	warns, err = configApplyPatch(patch)
	if err != nil {
		_ = os.Remove(tmp)
		return false, nil, err
	}
	if err := configCommitPort(tmp); err != nil {
		warns = append(warns, "端口文件未能更新，请重启后检查监听端口")
		return false, warns, nil
	}
	return true, warns, nil
}

// configParsePort 解析提交体里的 listen_port：未带该字段视为未变更；非法值返回结构化错误。
func configParsePort(body RequestBody) (changed bool, port int, err error) {
	v, ok := body["listen_port"]
	if !ok {
		return false, 0, nil
	}
	port = int(core.NumOr(v, 0))
	if port < 1 || port > 65535 {
		return false, 0, httpkit.NewHandlerError(400, "port_range_invalid", "端口范围 1-65535", model.NoteParams{"min": 1, "max": 65535})
	}
	return true, port, nil
}

// configStagePort 在 DataDir() 下用 CreateTemp 生成唯一临时文件写入端口值，预检
// 目录可写/有权限。临时文件名带随机后缀，并发保存不会互相覆盖；写失败清理临时文件
// 并返回 error，配置此时尚未落盘，不会留下半截状态。
func configStagePort(port int) (string, error) {
	f, err := os.CreateTemp(store.DataDir(), "port-*")
	if err != nil {
		return "", err
	}
	name := f.Name()
	if _, err := f.WriteString(core.Str(port)); err != nil {
		_ = f.Close()
		_ = os.Remove(name)
		return "", err
	}
	// 配置已落盘后端口文件才提交；先 fsync 临时文件，避免掉电留下空/半截 port 文件。
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(name)
		return "", err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(name)
		return "", err
	}
	if err := os.Chmod(name, 0o600); err != nil {
		_ = os.Remove(name)
		return "", err
	}
	return name, nil
}

// syncDataDirQuiet 对数据目录做一次尽力而为的 fsync，让 port 文件 rename 与
// 普通文件系统崩溃恢复语义对齐；部分文件系统不支持目录 fsync，失败不阻塞保存。
func syncDataDirQuiet() {
	if d, err := os.Open(store.DataDir()); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
}

// configCommitPort 配置保存成功后，把唯一临时端口文件原子 rename 成正式 port 文件。
// 只返回 error、不在内部写 HTTP 响应：由 handler 统一决定响应（200+warnings），
// 避免「先 500 后 200」的双响应。提交失败清掉临时文件；正式端口文件未被覆盖，旧值仍在。
func configCommitPort(tmp string) error {
	portFile := filepath.Join(store.DataDir(), "port")
	if err := atomicfs.RenameRetry(tmp, portFile); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	syncDataDirQuiet()
	return nil
}

// configValidateMusicDirs 校验提交的音乐目录，返回非 nil 即拒绝保存。
// 只校验新增/改动的目录：NAS 挂载或存储池临时离线时，已保存的目录允许保留，
// 否则用户连 SMTP / 企业微信通知设置都改不了。离线目录会在扫描阶段由
// BadRoots 拦截，不会导致半份扫描覆盖整库。
func configValidateMusicDirs(body RequestBody) error {
	v, ok := body["music_dirs"]
	if !ok {
		return nil
	}
	oldDirs := map[string]bool{}
	curDirs := store.ConfigStringList("music_dirs")
	// 前端设置页读取失败时会按空配置回填，保存就变成空数组把音乐目录全清了。
	// 这里兜一层：已有目录的情况下不允许提交空列表。
	if len(curDirs) > 0 && len(core.ParseStringList(v)) == 0 {
		return httpkit.NewHandlerError(400, "music_dirs_empty", "音乐目录不能为空（当前已配置 "+fmt.Sprint(len(curDirs))+" 个目录）", model.NoteParams{"count": len(curDirs)})
	}
	for _, p := range curDirs {
		oldDirs[filepath.Clean(strings.TrimSpace(p))] = true
	}
	for _, p := range core.ParseStringList(v) {
		p = strings.TrimSpace(p)
		if oldDirs[filepath.Clean(p)] {
			continue
		}
		if !store.ValidMusicDir(p) {
			return httpkit.NewHandlerError(400, "music_dir_invalid", "音乐目录不存在或不是绝对路径："+p, model.NoteParams{"path": p})
		}
	}
	return nil
}

// configApplyPatch 在锁内合并补丁并保存；返回非致命告警或结构化错误。
// 前端设置页每次都会带上 artist_aliases，即使一个字没改；必须在锁内
// 比较新旧值，否则每保存一次 SMTP / 标签设置都会白重建整套曲库视图。
func configApplyPatch(patch map[string]any) ([]string, error) {
	aliasesChanged := false
	warns, err := store.UpdateConfigWithWarnings(func(cfg map[string]any) error {
		if v, ok := patch["artist_aliases"]; ok {
			aliasesChanged = !SameStringList(v, cfg["artist_aliases"])
		}
		if v, ok := patch["music_dirs"]; ok && !SameStringList(v, cfg["music_dirs"]) {
			store.MarkMusicDirsUserSet(cfg)
		}
		store.MergeObj(cfg, patch)
		return nil
	})
	if err != nil {
		return nil, httpkit.NewHandlerError(500, "config_save_failed", "保存失败", causeDetail(err))
	}
	scan.InvalidateRenameAudioCache()
	// artist_aliases 存在 config.json 里、不经过曲库版本号；真的改了才让
	// 聚合视图缓存失效，否则歌手合并结果最长 5 分钟都不会刷新。
	if aliasesChanged {
		scan.LibraryCache.Reset()
	}
	return warns, nil
}

func (s *Server) status(r *http.Request) (httpkit.Response, error) {
	// 统计随曲库版本缓存：轮询时不再每次都在 dbRead 读锁里跑完整遍历。
	stats := StatsSnapshot()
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
