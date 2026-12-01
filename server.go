package main

// HTTP 服务：静态页面 + JSON API。与前端 app.js 的接口契约保持一致。

import (
	"embed"
	"encoding/json"
	"fmt"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const VERSION = "2.2.56"

// gatewayPrefix 按飞牛规则由 appName 生成；appName 已统一为 MusicLibDoc。
const gatewayPrefix = "/app/MusicLibDoc"

//go:embed web/* ui/*
var webFS embed.FS

type session struct {
	User     string
	Expire   time.Time
	LastSeen time.Time
}

var (
	sessMu   sync.Mutex
	sessions = map[string]session{}
)

// --- 版本更新检查（后台缓存 1 小时；失败则静默降级，不影响启动） ---
type updateInfo struct {
	Latest    string `json:"latest"`
	Current   string `json:"current"`
	HasUpdate bool   `json:"has_update"`
	URL       string `json:"url"`
	Note      string `json:"note,omitempty"`
}

var (
	updateMu     sync.Mutex
	updateCached updateInfo
	updateExpire time.Time
)

const updateRepo = "https://api.github.com/repos/fanyan1026/MusicLibDoc/releases/latest"

func checkUpdate(force bool) updateInfo {
	updateMu.Lock()
	if !force && !updateExpire.IsZero() && time.Now().Before(updateExpire) {
		defer updateMu.Unlock()
		return updateCached
	}
	updateMu.Unlock()

	info := updateInfo{Current: VERSION}
	client := &http.Client{Timeout: 8 * time.Second}
	req, err := http.NewRequest("GET", updateRepo, nil)
	if err != nil {
		updateMu.Lock()
		updateCached = info
		updateExpire = time.Now().Add(15 * time.Minute)
		updateMu.Unlock()
		return info
	}
	req.Header.Set("User-Agent", "MusicLibDoc/"+VERSION)
	resp, err := client.Do(req)
	if err != nil || resp.StatusCode >= 400 {
		updateMu.Lock()
		updateCached = info
		updateExpire = time.Now().Add(15 * time.Minute)
		updateMu.Unlock()
		return info
	}
	defer resp.Body.Close()
	var body struct {
		TagName string `json:"tag_name"`
		HTMLURL string `json:"html_url"`
		Body    string `json:"body"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil || body.TagName == "" {
		updateMu.Lock()
		updateCached = info
		updateExpire = time.Now().Add(15 * time.Minute)
		updateMu.Unlock()
		return info
	}
	latest := strings.TrimPrefix(body.TagName, "v")
	info.Latest = latest
	info.URL = body.HTMLURL
	info.HasUpdate = compareSemver(latest, VERSION) > 0
	info.Note = firstParagraph(body.Body)

	updateMu.Lock()
	updateCached = info
	updateExpire = time.Now().Add(1 * time.Hour)
	updateMu.Unlock()
	return info
}

func compareSemver(a, b string) int {
	ap := strings.FieldsFunc(a, func(r rune) bool { return r == '.' || r == '-' })
	bp := strings.FieldsFunc(b, func(r rune) bool { return r == '.' || r == '-' })
	for i := 0; i < len(ap) || i < len(bp); i++ {
		var an, bn int
		if i < len(ap) {
			n, _ := strconv.Atoi(ap[i])
			an = n
		}
		if i < len(bp) {
			n, _ := strconv.Atoi(bp[i])
			bn = n
		}
		if an != bn {
			if an > bn {
				return 1
			}
			return -1
		}
	}
	return 0
}

func firstParagraph(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	idx := strings.IndexAny(s, "\n#")
	if idx > 0 {
		s = strings.TrimSpace(s[:idx])
	}
	// 按 rune 截断：Release Note 首段常含中文，按字节切会把多字节字符劈成
	// 半个 UTF-8 序列，JSON 里变成 replacement char（更新提示乱码）。
	// 保留 200 个 rune 的预算，语义与原 200 字节接近但不会切坏字符。
	if utf8.RuneCountInString(s) > 200 {
		s = string([]rune(s)[:200]) + "…"
	}
	return s
}

func handler() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("/api/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, Obj{"ok": true, "version": VERSION,
			"token_enabled": tokenEnabled(), "setup_required": !tokenEnabled(),
			"platform": "go", "uptime": int(time.Since(startedAt).Seconds())})
	})

	mux.HandleFunc("/api/update", func(w http.ResponseWriter, r *http.Request) {
		force := r.URL.Query().Get("force") == "1"
		info := checkUpdate(force)
		writeJSON(w, 200, info)
	})

	mux.HandleFunc("/api/login", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			http.Redirect(w, r, "/login.html", http.StatusFound)
			return
		}
		body := readBody(r)
		user := strings.TrimSpace(str(body["username"]))
		pass := str(body["password"])
		// 计数键 = IP + 账号：反代下不同用户互不连坐；同一账号仍会被限流挡住爆破。
		key := clientIP(r) + "|" + strings.ToLower(user)
		if wait, locked := loginLocked(key); locked {
			w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())))
			writeErr(w, http.StatusTooManyRequests,
				fmt.Sprintf("登录尝试过于频繁，请 %d 秒后再试", int(wait.Seconds())))
			return
		}
		cfg := loadConfig()
		curUser, has := authOf(cfg)
		if !has {
			// 首次设置：必须带启动时生成的设置码，避免同一局域网里别人抢先设密码。
			if len(pass) < 4 {
				writeErr(w, 400, "密码至少 4 位")
				return
			}
			wantUser := user
			if wantUser == "" {
				wantUser = curUser
			}
			// 原子消费：锁内重读配置、校验设置码、写密码、保存成功后再删文件。
			// 并发请求不会互相覆盖；保存失败时哈希与文件都还在，可重试而非卡死。
			ok, err := store.ConsumeSetupCode(str(body["setup_code"]), wantUser, pass)
			if err != nil {
				writeErr(w, 500, "保存配置失败："+err.Error())
				return
			}
			if !ok {
				loginFail(key)
				writeErr(w, 401, "首次设置码不正确，或已被设置过，请看应用数据目录里的 setup-code.txt")
				return
			}
			user = wantUser
		} else {
			// 无论用户名是否正确都先跑完整的 KDF，避免「用户名错时短路、
			// 不计算哈希」产生的响应耗时差被用来枚举管理员账号。
			passOK := passwordOK(cfg, pass)
			if user != curUser || !passOK {
				loginFail(key)
				writeErr(w, 401, "账号或密码不正确")
				return
			}
		}
		loginOK(key)
		// 老配置里是明文密码：登录成功后顺手升级成哈希（走锁内读-改-写）。
		if cfgStr(cfg, "access_token") != "" {
			_ = store.UpdateConfig(func(c Obj) error {
				c["username"] = curUser
				setPassword(c, pass)
				return nil
			})
		}
		// 网关模式靠 X-Trim-Userid 鉴权，不需要会话 Cookie；若签发 Path=/
		// 的 Cookie，令牌会被发往同一 NAS 主机上的其它应用，存在泄露风险。
		isGateway, _ := r.Context().Value(gatewayCtxKey{}).(bool)
		if !isGateway {
			tok := newSessionToken()
			sessMu.Lock()
			sessions[tok] = session{User: user, Expire: time.Now().Add(7 * 24 * time.Hour), LastSeen: time.Now()}
			sessMu.Unlock()
			secure := r.TLS != nil || trustedProxyForwardedHTTPS(r)
			http.SetCookie(w, &http.Cookie{Name: "ld_sess", Value: tok, Path: "/", HttpOnly: true,
				Secure: secure, SameSite: http.SameSiteLaxMode, MaxAge: 7 * 24 * 3600})
		}
		writeJSON(w, 200, Obj{"ok": true, "message": "已登录"})
	})

	mux.HandleFunc("/api/logout", func(w http.ResponseWriter, r *http.Request) {
		if c, err := r.Cookie("ld_sess"); err == nil {
			sessMu.Lock()
			delete(sessions, c.Value)
			sessMu.Unlock()
		}
		// 与登录对称：网关模式没有签发 Cookie，也就不发清除 Cookie。
		isGateway, _ := r.Context().Value(gatewayCtxKey{}).(bool)
		if !isGateway {
			http.SetCookie(w, &http.Cookie{Name: "ld_sess", Value: "", Path: "/", MaxAge: -1, HttpOnly: true})
		}
		writeJSON(w, 200, Obj{"ok": true})
	})

	mux.HandleFunc("/api/password", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		body := readBody(r)
		user := strings.TrimSpace(str(body["username"]))
		pass := str(body["password"])
		cfg := loadConfig()
		curUser, _ := authOf(cfg)
		if user == "" {
			user = curUser
		}
		if pass != "" && len(pass) < 4 {
			writeErr(w, 400, "新密码至少 4 位")
			return
		}
		if pass == "" && user == curUser {
			writeErr(w, 400, "没有要修改的内容")
			return
		}
		if err := store.UpdateConfig(func(c Obj) error {
			c["username"] = user
			if pass != "" {
				setPassword(c, pass)
			}
			return nil
		}); err != nil {
			writeErr(w, 500, "保存失败")
			return
		}
		sessMu.Lock()
		sessions = map[string]session{}
		sessMu.Unlock()
		writeJSON(w, 200, Obj{"ok": true, "message": "已保存，请用新账号密码重新登录"})
	}))

	mux.HandleFunc("/api/config", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			cfg := loadConfig()
			writeJSON(w, 200, configForClient(cfg))
			return
		}
		// 只开放 GET / POST：此前 PUT / DELETE / PATCH 也会落进保存分支写配置。
		if r.Method != "POST" {
			writeErr(w, 405, "只支持 GET / POST")
			return
		}
		body := readBody(r)
		if v, ok := body["music_dirs"]; ok {
			// 只校验新增/改动的目录：NAS 挂载或存储池临时离线时，已保存的目录
			// 允许保留，否则用户连 SMTP / 企业微信通知设置都改不了。离线目录
			// 会在扫描阶段由 BadRoots 拦截，不会导致半份扫描覆盖整库。
			oldDirs := map[string]bool{}
			for _, p := range parseStringList(loadConfig()["music_dirs"]) {
				oldDirs[filepath.Clean(strings.TrimSpace(p))] = true
			}
			for _, p := range parseStringList(v) {
				p = strings.TrimSpace(p)
				if oldDirs[filepath.Clean(p)] {
					continue
				}
				if !validMusicDir(p) {
					writeErr(w, 400, "音乐目录不存在或不是绝对路径："+p)
					return
				}
			}
		}
		patch := sanitizeConfigPatch(body)
		if len(patch) == 0 {
			writeErr(w, 400, "没有可保存的设置")
			return
		}
		// 锁内完成「读旧配置 → 合并补丁 → 保存」，避免并发写互相覆盖。
		// 前端设置页每次都会带上 artist_aliases，即使一个字没改；必须在锁内
		// 比较新旧值，否则每保存一次 SMTP / 标签设置都会白重建整套曲库视图。
		aliasesChanged := false
		if err := store.UpdateConfig(func(cfg Obj) error {
			if v, ok := patch["artist_aliases"]; ok {
				aliasesChanged = !sameStringList(v, cfg["artist_aliases"])
			}
			mergeObj(cfg, patch)
			return nil
		}); err != nil {
			writeErr(w, 500, "保存失败")
			return
		}
		invalidateRenameAudioCache()
		// artist_aliases 存在 config.json 里、不经过曲库版本号；真的改了才让
		// 聚合视图缓存失效，否则歌手合并结果最长 5 分钟都不会刷新。
		if aliasesChanged {
			libraryCache.Reset()
		}
		writeJSON(w, 200, Obj{"ok": true, "config": configForClient(loadConfig())})
	}))

	mux.HandleFunc("/api/artist-aliases/suggest", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" {
			writeErr(w, 405, "只支持 POST")
			return
		}
		// 联网别名查询最多跑 120 秒，同步接口会被飞牛网关判 504。
		// 改为后台任务：秒回 job 快照，结果通过 /api/job 的 summary 取回。
		j := startArtistAliases()
		writeJSON(w, 200, j.snapshot())
	}))

	mux.HandleFunc("/api/status", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		var stats Obj
		dbRead(func(db Obj) {
			stats = computeStats(db)
		})
		running, queued := jm.list()
		var last interface{} = nil
		jm.mu.Lock()
		if jm.lastDone != nil {
			last = jm.lastDone.snapshot()
		}
		jm.mu.Unlock()
		// 不再把整份 config 塞进状态接口：里面有 access_token_hash、第三方 Cookie。
		writeJSON(w, 200, Obj{"stats": stats, "running": running, "queued": queued, "job": last})
	}))

	mux.HandleFunc("/api/library", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, libraryCache.Get())
	}))

	mux.HandleFunc("/api/tracks", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		tracks := trackList()
		out := make([]interface{}, 0, len(tracks))
		for _, t := range tracks {
			out = append(out, t)
		}
		writeJSON(w, 200, Obj{"tracks": out})
	}))

	mux.HandleFunc("/api/track", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		id := r.URL.Query().Get("id")
		rec := trackByID(id)
		if rec == nil {
			writeErr(w, 404, "曲目不存在")
			return
		}
		writeJSON(w, 200, Obj{"ok": true, "track": rec})
	}))

	mux.HandleFunc("/api/job", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		id := r.URL.Query().Get("id")
		j := jm.get(id)
		if j == nil {
			writeErr(w, 404, "任务不存在")
			return
		}
		writeJSON(w, 200, j.snapshot())
	}))

	mux.HandleFunc("/api/jobs", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		running, queued := jm.list()
		writeJSON(w, 200, Obj{"running": running, "queued": queued})
	}))

	mux.HandleFunc("/api/job/cancel", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		body := readBody(r)
		j := jm.get(str(body["id"]))
		if j == nil {
			writeErr(w, 404, "任务不存在")
			return
		}
		if j.RequestCancel() {
			writeJSON(w, 200, Obj{"ok": true, "message": "已请求取消，当前这一步做完就停"})
		} else {
			writeJSON(w, 200, Obj{"ok": false, "message": "任务已经结束"})
		}
	}))

	mux.HandleFunc("/api/scan", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		body := readBody(r)
		full, _ := body["full"].(bool)
		if jm.activeByKind("scan") != nil || jm.activeByKind("auto") != nil {
			writeErr(w, 409, "已有扫描任务在进行，等它完成后再扫")
			return
		}
		j := startScan(loadDBShared(), full, "扫描曲库", str(body["bi"]))
		if j == nil {
			writeErr(w, 409, "已有扫描任务在进行，等它完成后再扫")
			return
		}
		writeJSON(w, 200, j.snapshot())
	}))

	mux.HandleFunc("/api/fix", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		body := readBody(r)
		title := str(body["title"])
		if title == "" {
			title = "修复歌词"
		}
		j := startFix(body, title)
		writeJSON(w, 200, j.snapshot())
	}))

	mux.HandleFunc("/api/download", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		body := readBody(r)
		title := str(body["title"])
		if title == "" {
			title = "匹配歌词"
		}
		j := startDownload(body, title)
		writeJSON(w, 200, j.snapshot())
	}))

	mux.HandleFunc("/api/verify", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		body := readBody(r)
		j := startVerify(body, "核对歌词内容")
		writeJSON(w, 200, j.snapshot())
	}))

	mux.HandleFunc("/api/fix/quick", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		body := readBody(r)
		j := startQuickFix(body)
		writeJSON(w, 200, j.snapshot())
	}))

	mux.HandleFunc("/api/auto", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		body := readBody(r)
		title := str(body["title"])
		if title == "" {
			title = "全自动整理"
		}
		if autoScrapeBusy.Load() {
			writeJSON(w, 409, Obj{"error": "自动刮削正在运行，请稍后再试"})
			return
		}
		j := startAuto(body, title)
		if j == nil {
			writeJSON(w, 409, Obj{"error": "已有扫描或全自动任务在运行"})
			return
		}
		writeJSON(w, 200, j.snapshot())
	}))

	mux.HandleFunc("/api/auto-scrape", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			writeJSON(w, 200, autoScrapeSnapshot())
			return
		}
		if jm.activeByKind("scan") != nil || jm.activeByKind("auto") != nil || jm.activeByKind("download") != nil {
			writeErr(w, 409, "已有扫描、自动或下载任务在运行")
			return
		}
		if !autoScrapeBusy.CompareAndSwap(false, true) {
			writeErr(w, 409, "已有扫描、自动或下载任务在运行")
			return
		}
		go func() {
			defer func() { autoScrapeBusy.Store(false) }()
			runAutoScrapeCycle()
		}()
		writeJSON(w, 200, Obj{"ok": true, "message": "已开始检查新增/变更曲目"})
	}))

	mux.HandleFunc("/api/notify/test", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		cfg := loadConfig()
		body := readBody(r)
		// 允许用当前表单里的值直接测试，不必先保存；凭据留空仍沿用已保存的值
		// （sanitizeConfigPatch 现在不会把空的只写字段放进 patch）。
		if raw, ok := body["notify"].(Obj); ok && len(raw) > 0 {
			patch := sanitizeConfigPatch(Obj{"notify": raw})
			cfg = mergeObj(cfg, patch)
		}
		// channel=email/wecom 时只测指定通道；不传则保持旧行为，两个通道都按启用状态测试。
		writeJSON(w, 200, sendNotifyTest(cfg, str(body["channel"])))
	}))

	mux.HandleFunc("/api/candidates", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		// 多源检索 + 逐条拉正文耗时长，改为后台任务：接口秒回 job 快照，
		// 结果通过 /api/job 的 summary 返回，避免飞牛网关超时（504）。
		req := Obj{"track_id": q.Get("track_id")}
		for _, k := range []string{"title", "artist", "album"} {
			if v := q.Get(k); v != "" {
				req[k] = v
			}
		}
		j := startCandidates(req, "检索歌词候选")
		writeJSON(w, 200, j.snapshot())
	}))

	mux.HandleFunc("/api/candidates/save", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		body := readBody(r)
		id := str(body["track_id"])
		rec := trackByID(id)
		if rec == nil {
			writeErr(w, 404, "曲目不存在")
			return
		}
		if !trackLrcPathOK(rec) {
			writeErr(w, 403, "曲目音频或歌词路径不在音乐目录内，已拒绝写入")
			return
		}
		choice, _ := body["choice"].(Obj)
		dryRun := false
		if b, ok := body["dry_run"].(bool); ok {
			dryRun = b
		}
		src := str(choice["source"])
		cid := str(choice["id"])
		cfg := loadConfig()
		lyricOpt := lyricOptionsFromReq(body)
		cfg["bi"] = lyricOpt.Bi
		var hit *Candidate
		if text := str(choice["text"]); text != "" {
			// 前端已带回选中候选的完整正文：不再检索第二次（平台限流时原实现会 404 / 任务失败）
			hit = &Candidate{Source: src, ID: cid, Text: text}
		} else {
			cands := searchAll(rec, cfg, 5)
			for i := range cands {
				if cands[i].Source == src && cands[i].ID == cid {
					hit = &cands[i]
					break
				}
			}
			if hit == nil {
				for i := range cands {
					if cands[i].Source == src && str(choice["title"]) != "" && cands[i].Title == str(choice["title"]) {
						hit = &cands[i]
						break
					}
				}
			}
		}
		if hit == nil {
			writeErr(w, 404, "这份候选已经失效，请重新检索")
			return
		}
		j := newJob("写入歌词", "save")
		hitCopy := *hit
		jm.submit(j, func(j *Job) {
			backupDir := ""
			if !dryRun && cfgBool(cfg, "auto_backup") {
				backupDir = newBackupDir()
			}
			path, lines, err := saveLyricWithOptions(rec, hitCopy.Text, dryRun, backupDir, lyricOpt)
			if err != nil {
				// 与 1.8.38 Python 版一致：候选只有说明文字、没有时间轴时，不报任务失败，
				// 按纯音乐处理（标记 + 写占位歌词），避免用户点“使用这份歌词”只看到失败。
				if !parseText(hitCopy.Text).HasTimeline && strings.Contains(err.Error(), "没有时间轴") {
					_, msg := setFlag(rec, "instrumental", true, dryRun)
					if !dryRun {
						fresh := recheckTrack(rec, str(rec["lrc_path"]), cfg)
						if err := saveTrack(fresh); err != nil {
							j.Logf("error", "占位歌词已写入，但曲库保存失败："+err.Error())
							j.SetSummary(Obj{"error": "占位歌词已写入，但曲库保存失败"})
							j.SetStatus("error")
							return
						}
					}
					j.Logf("warn", fmt.Sprintf("%s：%s", str(rec["name"]), msg))
					j.SetSummary(Obj{"applied": []interface{}{Obj{"id": id, "name": str(rec["name"]),
						"details": "候选没有时间轴，已按纯音乐处理"}}})
					j.SetStage("完成", "候选没有时间轴，已按纯音乐处理")
					j.SetStatus("done")
					return
				}
				j.Logf("error", err.Error())
				j.SetStatus("error")
				return
			}
			j.Logf("info", fmt.Sprintf("%s：%s 写入 %d 行", str(rec["name"]), hitCopy.Source, lines))
			if !dryRun {
				rec["lrc_path"] = path
				rec["lrc_name"] = filepath.Base(path)
				fresh := recheckTrack(rec, path, cfg)
				if err := saveTrack(fresh); err != nil {
					j.Logf("error", "歌词文件已写入，但曲库保存失败："+err.Error())
					j.SetSummary(Obj{"error": "歌词文件已写入，但曲库保存失败"})
					j.SetStatus("error")
					return
				}
			}
			j.SetSummary(Obj{"applied": []interface{}{Obj{"id": id, "name": str(rec["name"]),
				"details": fmt.Sprintf("%s → %d 行", hitCopy.Source, lines)}}})
			j.SetStage("完成", fmt.Sprintf("已写入 %d 行", lines))
			j.SetStatus("done")
		})
		writeJSON(w, 200, j.snapshot())
	}))

	mux.HandleFunc("/api/preview", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		id := r.URL.Query().Get("track_id")
		rec := trackByID(id)
		if rec == nil {
			writeErr(w, 404, "曲目不存在")
			return
		}
		if !trackLrcPathOK(rec) {
			writeErr(w, 403, "曲目或歌词路径不在音乐目录内")
			return
		}
		text, enc, needs := "", "", false
		if p := str(rec["lrc_path"]); p != "" {
			if raw, err := os.ReadFile(p); err == nil {
				info := detectEncoding(raw)
				text, enc, needs = info.Text, info.Encoding, info.NeedsConvert
			}
		}
		writeJSON(w, 200, Obj{"track": Obj{"name": str(rec["name"]), "title": str(rec["title"])},
			"lrc": text, "lrc_info": Obj{"encoding": enc, "needs_convert": needs}})
	}))

	mux.HandleFunc("/api/lrc/edit", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		id := r.URL.Query().Get("track_id")
		rec := trackByID(id)
		if rec == nil {
			writeErr(w, 404, "曲目不存在")
			return
		}
		if !trackLrcPathOK(rec) {
			writeErr(w, 403, "曲目或歌词路径不在音乐目录内")
			return
		}
		path := str(rec["lrc_path"])
		text := ""
		info := Obj{"encoding": "", "needs_convert": false}
		if path != "" {
			if raw, err := os.ReadFile(path); err == nil {
				di := detectEncoding(raw)
				text = di.Text
				info = Obj{"encoding": di.Encoding, "needs_convert": di.NeedsConvert}
			}
		}
		badLines := 0
		var samples []interface{}
		for i, ln := range strings.Split(text, "\n") {
			if strings.ContainsRune(ln, '\ufffd') {
				badLines++
				if len(samples) < 20 {
					samples = append(samples, Obj{"line": i + 1, "text": ln})
				}
			}
		}
		lines := len(parseText(text).Entries)
		writeJSON(w, 200, Obj{"track": Obj{"name": str(rec["name"])}, "text": text, "path": path,
			"lrc_info": info, "stats": Obj{"lines": lines, "bad_lines": badLines, "bad_samples": samples}})
	}))

	mux.HandleFunc("/api/lrc/save", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		body := readBody(r)
		id := str(body["id"])
		text := str(body["text"])
		dryRun := true
		if b, ok := body["dry_run"].(bool); ok {
			dryRun = b
		}
		rec := trackByID(id)
		if rec == nil {
			writeErr(w, 404, "曲目不存在")
			return
		}
		if !trackLrcPathOK(rec) {
			writeErr(w, 403, "曲目或歌词路径不在音乐目录内")
			return
		}
		text = normalizeText(text)
		target := str(rec["lrc_path"])
		if target == "" {
			stem := strings.TrimSuffix(filepath.Base(str(rec["path"])), filepath.Ext(str(rec["path"])))
			target = filepath.Join(filepath.Dir(str(rec["path"])), stem+".lrc")
		}
		lines := len(parseText(text).Entries)
		if !dryRun {
			// 同一个 .lrc 被两个请求/任务同时保存时会互相覆盖；写盘 + 复检 + 落库
			// 全程按目标路径串行，和 writeAudioTagsWithCover 用的是同一把路径锁。
			unlock := lockPath(target)
			defer unlock()
			backupDir := ""
			if cfgBool(loadConfig(), "auto_backup") {
				backupDir = newBackupDir()
			}
			if err := writeTextWithBackup(target, text, backupDir); err != nil {
				writeErr(w, 500, "写入失败："+err.Error())
				return
			}
			rec["lrc_path"] = target
			rec["lrc_name"] = filepath.Base(target)
			rec["edited_at"] = time.Now().Unix()
			fresh := recheckTrack(rec, target, loadConfig())
			applyManual(fresh, manualOf(rec), nil)
			if err := saveTrack(fresh); err != nil {
				writeErr(w, 500, "歌词文件已写入，但曲库保存失败："+err.Error())
				return
			}
		}
		writeJSON(w, 200, Obj{"ok": true, "message": "歌词已保存", "lines": lines,
			"bytes": len([]byte(text)), "path": target})
	}))

	mux.HandleFunc("/api/lyrics", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		id := r.URL.Query().Get("track")
		rec := trackByID(id)
		if rec == nil {
			writeErr(w, 404, "曲目不存在")
			return
		}
		// 与 1.8.38 app.py 的 _track_or_err 一致：只允许曲库里的音乐目录内文件
		if !trackLrcPathOK(rec) {
			writeErr(w, 403, "曲目或歌词路径不在音乐目录内")
			return
		}
		p := str(rec["lrc_path"])
		text, enc := "", ""
		if p != "" {
			if b, err := os.ReadFile(p); err == nil {
				di := detectEncoding(b)
				text, enc = di.Text, di.Encoding
			}
		}
		parsed := parseText(text)
		var plain []interface{}
		for _, e := range parsed.Entries {
			plain = append(plain, Obj{"t": e.Start, "text": e.Text})
		}
		// 双语交错：同一时间戳的两行并成一条（英文在上、中文在下）
		merged := mergeSameTimeForPlay(parsed.Entries)
		lines := merged
		meta := Obj{}
		for k, v := range parsed.Meta {
			meta[k] = v
		}
		audio := probeStream(str(rec["path"]))
		play := Obj{"sample_rate": audio["sample_rate"], "bits": audio["bits"],
			"channels": audio["channels"], "fix": false, "transcode": false}
		isFlac := strings.EqualFold(filepath.Ext(str(rec["path"])), ".flac")
		if isFlac && flacBadPicture(str(rec["path"])) {
			play["fix"] = true
		}
		if needsTranscode(audio) && findFFmpeg() != "" {
			play["transcode"] = true
		}
		biCount := 0
		for _, l := range lines {
			if o, ok := l.(Obj); ok && strings.Contains(str(o["text"]), "\n") {
				biCount++
			}
		}
		rawOut := text
		if len([]rune(rawOut)) > 3000 {
			rawOut = string([]rune(rawOut)[:3000])
		}
		dur, _ := rec["duration"].(float64)
		writeJSON(w, 200, Obj{"lines": lines, "plain": plain, "encoding": enc, "raw": rawOut,
			"bilingual": biCount, "meta": meta, "duration": dur, "play": play,
			"track": str(rec["name"])})
	}))

	mux.HandleFunc("/api/audio", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		id := r.URL.Query().Get("track")
		rec := trackByID(id)
		if rec == nil {
			writeErr(w, 404, "曲目不存在")
			return
		}
		path := str(rec["path"])
		conf := loadConfig()
		if !safeInside(path, parseStringList(conf["music_dirs"])) {
			writeErr(w, 403, "曲目路径不在音乐目录内")
			return
		}
		fi, err := os.Stat(path)
		if err != nil || fi.IsDir() {
			writeErr(w, 404, "音频文件不存在")
			return
		}
		serveAudio(w, r, rec, path)
	}))

	// Diagnostics: 打开 http://NAS:8899/api/diag/cover 看封面管线断在哪一步。
	mux.HandleFunc("/api/diag/cover", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		var tracks []Obj
		dbRead(func(db core.Obj) {
			all := dbTracks(db)
			for _, v := range all {
				if t, ok := v.(Obj); ok {
					tracks = append(tracks, t)
				}
			}
		})
		fmt.Fprintf(w, "tracks total: %d\n", len(tracks))

		// Check album_dir field
		noDir := 0
		hasDir := 0
		hasEmbeddedPath := 0
		hasOldEmbedded := 0
		for _, t := range tracks {
			if str(t["album_dir"]) != "" {
				hasDir++
			} else {
				noDir++
			}
			if str(t["cover_embedded_path"]) != "" {
				hasEmbeddedPath++
			}
			if v, ok := t["cover_embedded"]; ok {
				switch v.(type) {
				case string:
					hasOldEmbedded++
				case []byte, []interface{}:
					hasOldEmbedded++
				}
			}
		}
		fmt.Fprintf(w, "with album_dir: %d  (empty: %d)\n", hasDir, noDir)
		fmt.Fprintf(w, "with cover_embedded_path: %d\n", hasEmbeddedPath)
		fmt.Fprintf(w, "with old cover_embedded: %d\n", hasOldEmbedded)

		// Group by album, print first 15
		byAlbum := map[string][]Obj{}
		for _, t := range tracks {
			aid := str(t["album_id"])
			if aid != "" {
				byAlbum[aid] = append(byAlbum[aid], t)
			}
		}
		fmt.Fprintf(w, "unique albums: %d\n\n", len(byAlbum))

		n := 0
		for aid, ts := range byAlbum {
			if n >= 15 {
				break
			}
			first := ts[0]
			dir := str(first["album_dir"])
			single, _ := first["is_single"].(bool)
			if !single && len(ts) == 1 && strings.TrimSpace(str(first["album_artist_tag"])) == "" {
				single = true
			}
			top := !single
			var findCv, embCv, finalCv string
			if dir == "" {
				findCv = "(album_dir empty)"
			} else {
				findCv = findCover(dir, top)
				if findCv == "" {
					findCv = "(not found)"
				}
			}
			embCv = coverFromEmbedded(ts)
			if embCv == "" {
				embCv = "(not found)"
			}
			finalCv = coverURL(aid, dir, top, ts)
			if finalCv == "" {
				finalCv = "(EMPTY — 这就是问题！)"
			}
			// ID 通常是 hash，但诊断接口要对任何数据都安全：短 ID/非 ASCII 时
			// 直接切片会 panic 或切出半个 UTF-8 字符，用 rune 安全截断。
			shortID := aid
			rs := []rune(aid)
			if len(rs) > 8 {
				shortID = string(rs[:8])
			}
			fmt.Fprintf(w, "ALBUM %s  single=%v top=%v\n", shortID, single, top)
			fmt.Fprintf(w, "  dir      = %s\n", dir)
			fmt.Fprintf(w, "  findCover= %s\n", findCv)
			fmt.Fprintf(w, "  embedded = %s\n", embCv)
			fmt.Fprintf(w, "  FINAL    = %s\n\n", finalCv)
			n++
		}
	}))

	mux.HandleFunc("/api/cover", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		albumID := r.URL.Query().Get("album")
		lib := libraryCache.Get()
		// 缓存为空 / builder 未注入时 albums 可能是 nil，直接断言会 panic。
		albums, _ := lib["albums"].([]Obj)
		for _, al := range albums {
			if str(al["id"]) == albumID {
				single, _ := al["single"].(bool)
				if cover := findCover(str(al["dir"]), !single); cover != "" {
					serveCover(w, r, cover)
					return
				}
				// 目录里找不到封面，兜底从音频文件内嵌封面读取。
				if cover := coverEmbeddedForAlbum(al); cover != "" {
					serveCover(w, r, cover)
					return
				}
			}
		}
		http.NotFound(w, r)
	}))

	mux.HandleFunc("/api/report", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		rows := [][]string{{"曲目", "专辑", "状态", "问题", "详情", "歌词路径"}}
		lib := libraryCache.Get()
		// 缓存为空 / builder 未注入时 albums 可能是 nil，直接断言会 panic。
		albums, _ := lib["albums"].([]Obj)
		for _, al := range albums {
			tracks, _ := al["tracks"].([]interface{})
			for _, tv := range tracks {
				t, ok := tv.(Obj)
				if !ok {
					continue
				}
				var codes, details []string
				if iss, ok := t["issues"].([]interface{}); ok {
					for _, iv := range iss {
						if i, ok := iv.(Obj); ok {
							codes = append(codes, str(i["label"]))
							details = append(details, str(i["detail"]))
						}
					}
				}
				rows = append(rows, []string{str(t["name"]), str(al["name"]), str(t["status"]),
					strings.Join(codes, " / "), strings.Join(details, "；"), str(t["lrc_name"])})
			}
		}
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", "attachment; filename=MusicLibDoc-report.csv")
		w.Write([]byte("\xEF\xBB\xBF"))
		for _, r := range rows {
			for i := range r {
				r[i] = csvCell(r[i])
			}
			w.Write([]byte(strings.Join(r, ",") + "\n"))
		}
	}))

	mux.HandleFunc("/api/logs", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		b, err := os.ReadFile(store.LogFile())
		if err != nil {
			writeJSON(w, 200, Obj{"text": ""})
			return
		}
		lines := strings.Split(string(b), "\n")
		if len(lines) > 400 {
			lines = lines[len(lines)-400:]
		}
		writeJSON(w, 200, Obj{"text": strings.Join(lines, "\n")})
	}))

	mux.HandleFunc("/api/cache", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		files, size := playCacheStats()
		writeJSON(w, 200, Obj{"files": files, "bytes": size, "dir": "playcache"})
	}))

	mux.HandleFunc("/api/cache/clear", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" {
			writeJSON(w, 405, Obj{"error": "只支持 POST"})
			return
		}
		files, size, failed := clearPlayCache()
		msg := fmt.Sprintf("已清理 %d 个试听缓存文件，释放 %s", files, humanBytes(size))
		if len(failed) > 0 {
			msg += fmt.Sprintf("；%d 个文件删除失败", len(failed))
		}
		writeJSON(w, 200, Obj{"ok": true, "files": files, "bytes": size, "failed": failed, "message": msg})
	}))

	mux.HandleFunc("/api/sources", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		cfg := loadConfig()
		src := Obj{}
		for _, name := range []string{"lrclib", "netease", "qq"} {
			state := "unknown"
			msg := ""
			if providerOn(cfg, name) {
				if name == "lrclib" {
					if lr, ok := cfg["lrclib"].(Obj); ok && str(lr["contact"]) == "" {
						state, msg = "warn", "LRCLIB 对匿名客户端限流较严，建议在「歌词选项」填联系邮箱；遇到 429 或提示受限时尤其需要"
					} else {
						state = "ok"
					}
				} else {
					state = "ok"
				}
			} else {
				state, msg = "warn", "已在设置里关闭"
			}
			label := map[string]string{"lrclib": "LRCLIB", "netease": "网易云", "qq": "QQ音乐"}[name]
			src[name] = Obj{"state": state, "message": msg, "ts": time.Now().Unix(), "label": label}
		}
		out := Obj{"sources": src}
		if r.URL.Query().Get("probe") == "1" {
			sample := Obj{"netease": 0, "qq": 0, "qq_lyric": false}
			probeTrack := Obj{"title": "海阔天空", "artist": "BEYOND", "duration": 0}
			if c := searchNetease(cfg, probeTrack, 8); len(c) > 0 {
				sample["netease"] = len(c)
			}
			if c := searchQQ(cfg, probeTrack, 8); len(c) > 0 {
				sample["qq"] = len(c)
				if lyric := qqLyric(cfg, c[0].ID); strings.TrimSpace(lyric) != "" {
					sample["qq_lyric"] = true
				}
			}
			_ = probeTrack
			out["sample"] = sample
		}
		writeJSON(w, 200, out)
	}))

	mux.HandleFunc("/api/cookie/check", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" {
			writeErr(w, 405, "只支持 POST")
			return
		}
		body := readBody(r)
		cfg := loadConfig()
		netCookie := providerCookie(cfg, "netease")
		qqCookie := providerCookie(cfg, "qq")
		// 只有显式粘贴了新 Cookie 才覆盖；空串表示「沿用已保存的 Cookie」。
		// 保存后前端输入框出于安全不回显明文，若把空串当成覆盖值，重新打开
		// 设置页的自动检测就会误报「未填写」，让人以为 Cookie 没保存上。
		if v, ok := body["netease"]; ok {
			if s := strings.TrimSpace(str(v)); s != "" {
				netCookie = s
			}
		}
		if v, ok := body["qq"]; ok {
			if s := strings.TrimSpace(str(v)); s != "" {
				qqCookie = s
			}
		}
		netState, netMsg := neteaseCookieHealth(cfg, netCookie)
		qqState, qqMsg := qqCookieHealth(cfg, qqCookie)
		now := time.Now().Unix()
		writeJSON(w, 200, Obj{
			"netease": Obj{"state": netState, "message": netMsg, "ts": now},
			"qq":      Obj{"state": qqState, "message": qqMsg, "ts": now},
		})
	}))

	mux.HandleFunc("/api/netprobe", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		hosts := []string{"lrclib.net:443", "music.163.com:443", "u.y.qq.com:443"}
		var rows []interface{}
		okCount := 0
		for _, h := range hosts {
			start := time.Now()
			conn, err := net.DialTimeout("tcp", h, 4*time.Second)
			ms := time.Since(start).Milliseconds()
			cell := Obj{"ok": err == nil, "ms": ms}
			if err != nil {
				cell["err"] = err.Error()
			} else {
				okCount++
				conn.Close()
			}
			rows = append(rows, Obj{"host": h, "ipv4": []interface{}{}, "tcp4": cell,
				"tls4": cell, "tcp6": nil, "http": cell})
		}
		verdict := "三个源都连不上，检查 NAS 的出网 / DNS / 代理设置"
		if okCount == len(hosts) {
			verdict = "三个源都能直连，歌词检索应该没问题"
		} else if okCount > 0 {
			verdict = fmt.Sprintf("%d/%d 个源可连通，失败的源会在检索时被跳过", okCount, len(hosts))
		}
		writeJSON(w, 200, Obj{"rows": rows, "verdict": verdict})
	}))

	mux.HandleFunc("/api/track/flag", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		body := readBody(r)
		id := str(body["id"])
		rec := trackByID(id)
		if rec == nil {
			writeErr(w, 404, "曲目不存在")
			return
		}
		dryRun := false
		if b, ok := body["dry_run"].(bool); ok {
			dryRun = b
		}
		flag := str(body["flag"])
		val, _ := body["value"].(bool)
		// 带读取基线落盘：标记只改 flags/manual 相关字段，后台任务在这期间
		// 写入的 lrc_path、标签、核对结论不能被整条记录覆盖。
		base := copyObj(rec)
		ok, msg := setFlag(rec, flag, val, dryRun)
		if !ok {
			writeErr(w, 400, msg)
			return
		}
		// 历史脏数据：旧版本可能把清空的 issues 存成 JSON null，这里无论取消还是
		// 标记都归一成 []，既修复库里的脏数据，也保证返回前端的记录不会让
		// t.issues.length 抛「Cannot read properties of null」。
		setIssues(rec, issueList(rec))
		if !dryRun {
			if err := saveTrackBatch([]Obj{rec}, []Obj{base}); err != nil {
				writeErr(w, 500, "标记保存失败："+err.Error())
				return
			}
		}
		writeJSON(w, 200, Obj{"ok": true, "message": msg, "track": rec})
	}))

	mux.HandleFunc("/api/track/flag-batch", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		body := readBody(r)
		ids := parseStringList(body["ids"])
		flag := str(body["flag"])
		val, _ := body["value"].(bool)
		dryRun := false
		if b, ok := body["dry_run"].(bool); ok {
			dryRun = b
		}
		if len(ids) == 0 {
			writeErr(w, 400, "未选择曲目")
			return
		}
		switch flag {
		case "instrumental", "perfect", "notbilingual", "clear":
		default:
			writeErr(w, 400, "不支持的标记："+flag)
			return
		}
		var tracks []interface{} = []interface{}{}
		var skipped []interface{} = []interface{}{}
		var updated []Obj
		var updatedBases []Obj
		var msgs []string
		for _, id := range ids {
			rec := trackByID(id)
			if rec == nil {
				skipped = append(skipped, Obj{"id": id, "reason": "曲目不存在（可能还没扫描）"})
				continue
			}
			base := copyObj(rec)
			if flag == "clear" {
				// 与 1.8.38 批量「取消标记」一致：三种人工标记一起撤销
				for _, n := range []string{"instrumental", "perfect", "notbilingual"} {
					setFlag(rec, n, false, true)
				}
				setIssues(rec, issueList(rec)) // 归一历史 null issues
				updated = append(updated, rec)
				updatedBases = append(updatedBases, base)
				tracks = append(tracks, rec)
				continue
			}
			if ok, msg := setFlag(rec, flag, val, dryRun); ok {
				setIssues(rec, issueList(rec)) // 同单曲入口：归一历史 null issues
				updated = append(updated, rec)
				updatedBases = append(updatedBases, base)
				msgs = append(msgs, msg)
				tracks = append(tracks, rec)
			} else {
				skipped = append(skipped, Obj{"id": id, "name": str(rec["name"]), "reason": msg})
			}
		}
		if len(updated) > 0 && !dryRun {
			// 一次落盘；带读取基线，避免覆盖并发任务刚写入的其它字段。
			if err := saveTrackBatch(updated, updatedBases); err != nil {
				writeErr(w, 500, "标记保存失败："+err.Error())
				return
			}
			libraryCache.Reset()
		}
		label := map[string]string{"perfect": "标记已处理", "instrumental": "标记纯音乐",
			"notbilingual": "标记非双语", "clear": "取消标记"}[flag]
		msg := label + fmt.Sprintf(" %d 首", len(tracks))
		if len(skipped) > 0 {
			msg += fmt.Sprintf("，跳过 %d 首", len(skipped))
		}
		_ = msgs
		writeJSON(w, 200, Obj{"ok": true, "message": msg, "tracks": tracks, "skipped": skipped})
	}))

	mux.HandleFunc("/api/album/versions", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		// 串行搜索多平台并拉专辑详情，改为后台任务避免网关超时（504）。
		req := Obj{"album_id": q.Get("album_id"), "album_name": q.Get("album_name"),
			"artist": q.Get("artist"), "platforms": q.Get("platforms")}
		j := startAlbumVersions(req, "查询专辑版本")
		writeJSON(w, 200, j.snapshot())
	}))

	mux.HandleFunc("/api/album/download/preview", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		body := readBody(r)
		// 逐首检索平台歌词生成差异，曲目多时很慢，改为后台任务避免网关超时（504）。
		j := startAlbumPreview(body, "生成整张专辑预览")
		writeJSON(w, 200, j.snapshot())
	}))

	mux.HandleFunc("/api/album/name", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		body := readBody(r)
		albumID := str(body["album_id"])
		if albumID == "" {
			writeErr(w, 400, "缺少 album_id")
			return
		}
		source := orDefault(str(body["source"]), "手动")
		pid := str(body["album_meta_id"])
		if pid == "" {
			pid = str(body["id"])
		}
		var songs []interface{}
		if v, ok := body["songs"].([]interface{}); ok {
			songs = v
		}
		var songsMeta []interface{}
		if v, ok := body["songs_meta"].([]interface{}); ok {
			songsMeta = v
		}
		tracksTotal := numOr(body["tracks_total"], 0)
		if pid != "" && len(songs) == 0 {
			if det := albumDetailFor(loadConfig(), source, pid); det != nil {
				songs = toAnySlice(det.Songs)
				songsMeta = songsMetaAny(det.SongsMeta)
				if tracksTotal == 0 {
					tracksTotal = float64(orDefaultInt(det.Size, len(det.Songs)))
				}
			}
		}
		meta := Obj{"name": str(body["name"]), "artist": str(body["artist"]),
			"year": numOr(body["year"], 0), "source": source, "id": pid,
			"tracks_total": tracksTotal, "songs": songs, "songs_meta": songsMeta,
			"score": numOr(body["score"], 100), "title_rate": numOr(body["title_rate"], 0),
			"version_diff": 0, "checked": time.Now().Unix(),
			"manual": true, "state": "auto"}
		if err := saveAlbumMeta(albumID, meta); err != nil {
			writeErr(w, 500, "保存专辑信息失败："+err.Error())
			return
		}
		// 默认只记录匹配，不下载。下载必须由前端明确传 download=true，
		// 并且走差异预览确认，避免“选个版本就整张覆盖”。
		download := false
		if b, ok := body["download"].(bool); ok {
			download = b
		}
		var ids []string
		for _, t := range trackList() {
			if str(t["album_id"]) == albumID {
				ids = append(ids, str(t["id"]))
			}
		}
		var job interface{}
		if download && len(ids) > 0 {
			j := startDownload(Obj{"ids": ids, "dry_run": false}, "整张专辑补歌词")
			job = j.snapshot()
		}
		writeJSON(w, 200, Obj{"ok": true, "songs": len(ids), "job": job})
	}))

	mux.HandleFunc("/api/albums/resolve", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		body := readBody(r)
		ids := parseStringList(body["album_ids"])
		if len(ids) == 0 {
			// 空 ids 以前会解析全库；误调用会把整库发到平台并写专辑元数据。
			writeErr(w, 400, "album_ids 不能为空")
			return
		}
		// 匹配是长耗时网络任务，改为后台队列执行，HTTP 立即返回任务快照，
		// 避免飞牛网关/反代等待超时返回 504（前端表现为「响应解析失败」）。
		if cur := jm.activeByKind("resolve"); cur != nil {
			writeJSON(w, 200, cur.snapshot())
			return
		}
		j := startResolve(body, "自动匹配专辑")
		writeJSON(w, 200, j.snapshot())
	}))

	// 静态资源
	sub, _ := fs.Sub(webFS, "web")
	fileServer := http.FileServer(http.FS(sub))
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		// 页面/脚本/样式每次启动都重新校验：手机浏览器常把旧版 UI 缓存住，
		// 表现就是「手机端跟不上 Web 端」。embed.FS 没有修改时间，只能显式声明。
		switch filepath.Ext(r.URL.Path) {
		case ".html", ".js", ".css", "":
			w.Header().Set("Cache-Control", "no-cache, must-revalidate")
		}
		// 除登录页外，所有 HTML 页面都要求已登录；将来新增页面默认受保护。
		// JS / CSS / 图标保持公开，登录页本身需要它们才能渲染。
		if (filepath.Ext(r.URL.Path) == ".html" && r.URL.Path != "/login.html") ||
			r.URL.Path == "/" {
			if !isAuthed(r) {
				http.Redirect(w, r, "/login.html", http.StatusFound)
				return
			}
		}
		if r.URL.Path == "/ui-icon.png" {
			if b, err := webFS.ReadFile("ui/ui-icon.png"); err == nil {
				w.Header().Set("Content-Type", "image/png")
				w.Write(b)
				return
			}
		}
		fileServer.ServeHTTP(w, r)
	})
	return guardedHandler(mux)
}

// gatewayLocationWriter 把应用内部产生的绝对跳转（例如 /login.html）
// 补上飞牛网关前缀，避免在 HTTPS 网关页面里跳到 NAS 根目录。
type gatewayLocationWriter struct {
	http.ResponseWriter
	prefix string
}
