package store

// 配置与数据目录：与 Python 版共用同一套 config.json / tracks.json，
// 所以曲库、备份、人工标记在切到 Go 版之后都能直接沿用。

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

var (
	dataDir    string
	backupRoot string
	logFile    string
	configFile string
	dbFile     string
	muFS       sync.Mutex
)

var audioExt = map[string]bool{
	".flac": true, ".mp3": true, ".m4a": true, ".ogg": true,
	".opus": true, ".wav": true, ".ape": true, ".wma": true,
}

type Obj = core.Obj

func initPaths() {
	if v := os.Getenv("TRIM_PKGVAR"); v != "" {
		dataDir = v
	} else {
		exe, _ := os.Executable()
		dataDir = filepath.Join(filepath.Dir(exe), "data")
	}
	backupRoot = filepath.Join(dataDir, "backups")
	logFile = filepath.Join(dataDir, "MusicLibDoc.log")
	configFile = filepath.Join(dataDir, "config.json")
	dbFile = filepath.Join(dataDir, "tracks.json")
	_ = os.MkdirAll(backupRoot, 0o755)
}

func logf(level, msg string) {
	line := fmt.Sprintf("[%s] [%s] %s\n", time.Now().Format("2006-01-02 15:04:05"), level, msg)
	muFS.Lock()
	defer muFS.Unlock()
	f, err := os.OpenFile(logFile, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err == nil {
		_, _ = f.WriteString(line)
		f.Close()
	}
}

func defaultConfig() Obj {
	return Obj{
		"music_dirs":             []interface{}{},
		"providers":              Obj{"lrclib": true, "netease": true, "qq": true},
		"cookies":                Obj{"netease": "", "qq": ""},
		"artist_aliases":         []interface{}{},
		"net":                    Obj{"prefer_ipv4": true, "proxy": ""},
		"lrclib":                 Obj{"contact": "", "app_id": ""},
		"auto_backup":            true,
		"min_match_score":        65,
		"skip_hidden":            true,
		"exclude_dirs":           []interface{}{"@eaDir", ".@__thumb", "#recycle", "@Recycle", "lost+found"},
		"rename_audio_with_lrc":  false,
		"write_instrumental_lrc": true,
		"tag_write":              false, // 刮削时是否把元数据（封面/标题/专辑等）写回音频文件；默认 false，保持存量行为
		"existing_compare":       "auto",
		"username":               "admin",
		"access_token":           "",
		"access_token_hash":      "",
		"jobs":                   Obj{"max_parallel": 3},
		"auto_scrape":            Obj{"enabled": false, "interval_minutes": 60, "max_batch": 200, "last_run": 0, "last_status": "", "last_summary": ""},
		"watch":                  Obj{"enabled": true, "debounce_seconds": 30},
		"notify":                 Obj{"email_enabled": false, "email_host": "", "email_port": 465, "email_tls": true, "email_user": "", "email_pass": "", "email_from": "", "email_to": "", "wecom_enabled": false, "wecom_webhook": "", "on_download": true, "on_auto": true, "on_error": true},
	}
}

func mergeObj(base Obj, over Obj) Obj {
	for k, v := range over {
		if dv, ok := base[k].(Obj); ok {
			if ov, ok2 := v.(Obj); ok2 {
				base[k] = mergeObj(dv, ov)
				continue
			}
		}
		base[k] = v
	}
	return base
}

// validMusicDirSyntax 只校验路径写法是否合法，不触碰磁盘。已保存的音乐目录
// 在 NAS 挂载/存储池离线时 os.Stat 会失败，若仍用 validMusicDir 去过滤配置，
// 用户改一个无关设置就会把这些目录从 config.json 里静默删掉。
func validMusicDirSyntax(p string) bool {
	p = strings.TrimSpace(p)
	if p == "" || !filepath.IsAbs(p) {
		return false
	}
	c := filepath.Clean(p)
	if c == string(os.PathSeparator) {
		return false
	}
	if vol := filepath.VolumeName(c); vol != "" && (c == vol || c == vol+string(os.PathSeparator)) {
		return false
	}
	return true
}

func validMusicDir(p string) bool {
	if !validMusicDirSyntax(p) {
		return false
	}
	info, err := os.Stat(filepath.Clean(strings.TrimSpace(p)))
	return err == nil && info.IsDir()
}

// sanitizeConfigPatch 只允许改设置页真正需要的字段。
// 以前 POST /api/config 会把任意 JSON 合并进配置，能改 access_token_hash，
// 也能把 music_dirs 写成 "/"，让后面的路径校验形同虚设。
func sanitizeConfigPatch(body Obj) Obj {
	out := Obj{}
	if v, ok := body["music_dirs"]; ok {
		var dirs []interface{}
		for _, x := range core.ParseStringList(v) {
			// 只做语法校验：已保存的目录在 NAS 离线时 stat 会失败，若在这里
			// 用 validMusicDir 过滤，保存任意设置都会把离线目录静默删掉。
			if validMusicDirSyntax(x) {
				dirs = append(dirs, filepath.Clean(strings.TrimSpace(x)))
			}
		}
		out["music_dirs"] = dirs
	}
	if v, ok := body["min_match_score"]; ok {
		n := int(core.NumOr(v, 65))
		if n < 0 {
			n = 0
		}
		if n > 100 {
			n = 100
		}
		out["min_match_score"] = n
	}
	if v, ok := body["existing_compare"]; ok {
		s := core.Str(v)
		if s == "auto" || s == "always" || s == "off" {
			out["existing_compare"] = s
		}
	}
	if v, ok := body["exclude_dirs"]; ok {
		var dirs []interface{}
		for _, x := range core.ParseStringList(v) {
			x = strings.TrimSpace(x)
			if x != "" {
				dirs = append(dirs, x)
			}
		}
		out["exclude_dirs"] = dirs
	}
	if v, ok := body["artist_aliases"]; ok {
		lines := core.ParseStringList(v)
		if s, ok := v.(string); ok {
			lines = strings.Split(s, "\n")
		}
		var aliases []interface{}
		for _, x := range lines {
			x = strings.TrimSpace(x)
			if x == "" || strings.HasPrefix(x, "#") || !strings.ContainsAny(x, "=＝") {
				continue
			}
			if len([]rune(x)) <= 200 {
				aliases = append(aliases, x)
			}
			if len(aliases) >= 500 {
				break
			}
		}
		out["artist_aliases"] = aliases
	}
	if raw, ok := body["providers"].(Obj); ok {
		p := Obj{}
		for _, k := range []string{"lrclib", "netease", "qq"} {
			if b, ok := raw[k].(bool); ok {
				p[k] = b
			}
		}
		out["providers"] = p
	}
	if raw, ok := body["cookies"].(Obj); ok {
		c := Obj{}
		// Cookie 是只写字段：留空表示保留旧值，只有显式输入新值才覆盖，
		// 避免页面（GET 已脱敏）回传空串把已保存的凭据清掉。
		for _, k := range []string{"netease", "qq"} {
			if s, ok := raw[k].(string); ok && strings.TrimSpace(s) != "" {
				c[k] = strings.TrimSpace(s)
			}
		}
		// 留空 = 保留，所以失效的 Cookie 需要一个显式的清除入口。
		// clear 里列出的平台写入空串，由 mergeObj 覆盖掉旧值。
		if cl, ok := raw["clear"]; ok {
			var keys []string
			switch v := cl.(type) {
			case []interface{}:
				for _, x := range v {
					if s, ok := x.(string); ok {
						keys = append(keys, s)
					}
				}
			case []string:
				keys = append(keys, v...)
			case string:
				keys = append(keys, v)
			}
			for _, k := range keys {
				if k == "netease" || k == "qq" {
					c[k] = ""
				}
			}
		}
		if len(c) > 0 {
			out["cookies"] = c
		}
	}
	// trusted_proxies：允许在设置页「网络选项」配置可信反代，避免 Docker/反代
	// 部署下所有用户被当成同一个 IP 触发登录锁定。只接受 IP / CIDR 字符串。
	if v, ok := body["trusted_proxies"]; ok {
		var list []interface{}
		for _, s := range core.ParseStringList(v) {
			s = strings.TrimSpace(s)
			if s == "" {
				continue
			}
			if net.ParseIP(s) == nil {
				if _, _, err := net.ParseCIDR(s); err != nil {
					continue
				}
			}
			list = append(list, s)
		}
		out["trusted_proxies"] = list
	}
	if raw, ok := body["net"].(Obj); ok {
		n := Obj{}
		if s, ok := raw["proxy"].(string); ok {
			n["proxy"] = s
		}
		if b, ok := raw["prefer_ipv4"].(bool); ok {
			n["prefer_ipv4"] = b
		}
		out["net"] = n
	}
	if raw, ok := body["lrclib"].(Obj); ok {
		l := Obj{}
		for _, k := range []string{"contact", "app_id"} {
			if s, ok := raw[k].(string); ok {
				l[k] = s
			}
		}
		out["lrclib"] = l
	}
	for _, k := range []string{"rename_audio_with_lrc", "skip_hidden", "write_instrumental_lrc", "auto_backup", "tag_write"} {
		if b, ok := body[k].(bool); ok {
			out[k] = b
		}
	}
	if raw, ok := body["jobs"].(Obj); ok {
		if n := int(core.NumOr(raw["max_parallel"], 0)); n >= 1 && n <= 8 {
			out["jobs"] = Obj{"max_parallel": n}
		}
	}
	if raw, ok := body["auto_scrape"].(Obj); ok {
		a := Obj{}
		if b, ok := raw["enabled"].(bool); ok {
			a["enabled"] = b
		}
		interval := int(core.NumOr(raw["interval_minutes"], 60))
		if interval < 5 {
			interval = 5
		}
		if interval > 1440 {
			interval = 1440
		}
		a["interval_minutes"] = interval
		batch := int(core.NumOr(raw["max_batch"], 200))
		if batch < 1 {
			batch = 1
		}
		if batch > 1000 {
			batch = 1000
		}
		a["max_batch"] = batch
		// last_run/last_status/last_summary 是后端运行状态，不接受客户端回传：
		// 老页面缓存或脚本不应覆盖自动刮削的真实状态。
		out["auto_scrape"] = a
	}
	if raw, ok := body["watch"].(Obj); ok {
		w := Obj{}
		if b, ok := raw["enabled"].(bool); ok {
			w["enabled"] = b
		}
		if _, ok := raw["debounce_seconds"]; ok {
			sec := int(core.NumOr(raw["debounce_seconds"], 30))
			if sec < 5 {
				sec = 5
			}
			if sec > 300 {
				sec = 300
			}
			w["debounce_seconds"] = sec
		}
		out["watch"] = w
	}
	if raw, ok := body["notify"].(Obj); ok {
		n := Obj{}
		for _, k := range []string{"email_enabled", "email_tls", "wecom_enabled", "on_download", "on_auto", "on_error"} {
			if b, ok := raw[k].(bool); ok {
				n[k] = b
			}
		}
		for _, k := range []string{"email_host", "email_user", "email_from", "email_to"} {
			if s, ok := raw[k].(string); ok {
				n[k] = strings.TrimSpace(s)
			}
		}
		// SMTP 授权码 / 企业微信 Webhook 是只写字段：GET 不回显，留空表示
		// 保留旧值，只有显式输入新值才覆盖。
		for _, k := range []string{"email_pass", "wecom_webhook"} {
			if s, ok := raw[k].(string); ok && strings.TrimSpace(s) != "" {
				n[k] = strings.TrimSpace(s)
			}
		}
		port := int(core.NumOr(raw["email_port"], 465))
		if port < 1 || port > 65535 {
			port = 465
		}
		n["email_port"] = port
		out["notify"] = n
	}
	return out
}

// cfgMu 保护「读配置 → 修改 → 保存」整个周期。atomicWriteMode 里的 muFS
// 只保证单次写盘原子，挡不住两个并发请求各自基于同一旧快照修改后互相覆盖。
var cfgMu sync.Mutex

// UpdateConfig 在锁内完成读-改-写，返回保存错误。所有需要写回配置的路径
// 都应走这里，避免并发写静默丢失更新。
func UpdateConfig(mutate func(cfg Obj) error) error {
	cfgMu.Lock()
	defer cfgMu.Unlock()
	cfg := loadConfig()
	if err := mutate(cfg); err != nil {
		return err
	}
	return saveConfig(cfg)
}

func loadConfig() Obj {
	cfg := defaultConfig()
	b, err := os.ReadFile(configFile)
	if err == nil {
		var stored Obj
		if json.Unmarshal(b, &stored) == nil {
			cfg = mergeObj(cfg, stored)
		}
	}
	return cfg
}

func atomicWrite(path, data string) error {
	return atomicWriteMode(path, data, 0o644)
}

// atomicWriteMode 允许调用方为含敏感字段的文件指定更严格权限；
// config.json 里有 Cookie、SMTP 密码和企业微信 Webhook，必须是 0600。
func atomicWriteMode(path, data string, mode os.FileMode) error {
	muFS.Lock()
	defer muFS.Unlock()
	tmp := fmt.Sprintf("%s.%d.tmp", path, time.Now().UnixNano())
	if err := os.WriteFile(tmp, []byte(data), mode); err != nil {
		return err
	}
	if err := os.Chmod(tmp, mode); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, path)
}

func saveConfig(cfg Obj) error {
	// 任务内使用的 cfg 克隆会带一个内部取消上下文标记（普通字符串），
	// 绝不能把它写进 config.json。
	if _, ok := cfg["__mld_request_ctx"]; ok {
		cp := make(Obj, len(cfg))
		for k, v := range cfg {
			if k == "__mld_request_ctx" {
				continue
			}
			cp[k] = v
		}
		cfg = cp
	}
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		// 以前忽略序列化错误会把 config.json 写成空内容，配置全丢。
		return err
	}
	return atomicWriteMode(configFile, string(b), 0o600)
}

// dbCorrupt 表示 tracks.json 读取/解析失败。此时内存里是空库，必须禁止
// 任何自动写盘，否则下一次扫描/保存会把损坏文件覆盖成空库，用户数据永久丢失。
var dbCorrupt atomic.Bool

// DBCorrupt 供上层判断曲库是否处于损坏保护状态。
func DBCorrupt() bool { return dbCorrupt.Load() }

// ClearDBCorrupt 由用户显式触发完整重扫后调用，解除写保护。
func ClearDBCorrupt() { dbCorrupt.Store(false) }

// validateDBShape 校验曲库顶层容易造成静默空数据的结构。只校验类型，不校验
// 业务字段：旧版本可能缺字段，但类型不对时 dbTracks/专辑逻辑会把它当成空 map
// 继续运行，下一次写库就会把原数据覆盖掉。
func validateDBShape(db Obj) error {
	if len(db) == 0 {
		return fmt.Errorf("曲库内容为空对象")
	}
	rawTracks, ok := db["tracks"]
	if !ok {
		return fmt.Errorf("曲库结构异常：缺少 tracks 字段")
	}
	tracks, ok := rawTracks.(Obj)
	if !ok {
		return fmt.Errorf("曲库结构异常：tracks 字段不是对象")
	}
	// 顶层 tracks 是对象还不够：单个条目的值若是字符串/数组，后续
	// dbTracks(...).(Obj) 会静默跳过，曲目在界面上等于“消失”，直到下次
	// 写库把整条记录彻底覆盖。这里直接把异常条目当作损坏库处理并留档。
	for id, v := range tracks {
		if _, ok := v.(Obj); !ok {
			return fmt.Errorf("曲库结构异常：tracks[%s] 不是对象", id)
		}
	}
	for _, key := range []string{"albums", "album_meta"} {
		if v, ok := db[key]; ok && v != nil {
			if _, good := v.(Obj); !good {
				return fmt.Errorf("曲库结构异常：%s 字段不是对象", key)
			}
		}
	}
	if v, ok := db["orphans"]; ok && v != nil {
		switch v.(type) {
		case []interface{}, []string:
		default:
			return fmt.Errorf("曲库结构异常：orphans 字段不是数组")
		}
	}
	return nil
}

func loadDB() Obj {
	// NAS 瞬时 I/O 抖动常表现为一次 ReadFile 失败；重试几次再判定损坏，
	// 避免启动瞬间把正常曲库当成坏库而进入写保护。
	var b []byte
	var err error
	for attempt := 0; attempt < 3; attempt++ {
		b, err = os.ReadFile(dbFile)
		if err == nil || os.IsNotExist(err) {
			break
		}
		if attempt < 2 {
			time.Sleep(250 * time.Millisecond)
		}
	}
	readOK := err == nil
	if readOK {
		var db Obj
		if uerr := json.Unmarshal(b, &db); uerr != nil {
			err = uerr
		} else if db == nil {
			err = fmt.Errorf("曲库内容为空对象")
		} else {
			// tracks / albums / album_meta / orphans 的类型必须一次校验完。
			// 只校验 tracks 时，albums 是数组或字符串也能通过，后续扫描会把
			// 专辑匹配信息静默当成空 map 覆盖掉。
			if err = validateDBShape(db); err == nil {
				// 老库可能没有 lrc_name（2.0.2 早期 inspect 漏写），读入时补上，免得界面/报表空着
				if tm, ok := db["tracks"].(Obj); ok {
					for _, v := range tm {
						t, ok := v.(Obj)
						if !ok {
							continue
						}
						if core.Str(t["lrc_name"]) == "" {
							if p := core.Str(t["lrc_path"]); p != "" {
								t["lrc_name"] = core.LrcNameOf(p)
							}
						}
					}
				}
				return db
			}
		}
	}
	// 只有「首次启动、文件不存在」才允许按空库启动。
	if os.IsNotExist(err) {
		return Obj{"updated": 0, "tracks": Obj{}}
	}
	// 其余情况都说明磁盘上的曲库此刻不可信：权限错误、NAS 瞬时 I/O 失败、
	// 文件被锁，或文件读到了但 JSON 解析失败/结构异常。一律进入写保护，避免
	// 内存空库在后续扫描/保存时把原文件覆盖掉。
	dbCorrupt.Store(true)
	if readOK {
		// 解析失败或结构异常：改名留档，避免后续写操作覆盖原始内容。
		corrupt := fmt.Sprintf("%s.corrupt-%d", dbFile, time.Now().Unix())
		if renErr := os.Rename(dbFile, corrupt); renErr == nil {
			logf("ERROR", "曲库文件损坏或结构异常，已备份为 "+filepath.Base(corrupt)+"；已暂停自动写库，请重新完整扫描后恢复")
		} else {
			logf("ERROR", "曲库文件损坏或结构异常且无法改名保留："+renErr.Error()+"；已暂停自动写库，请重新完整扫描后恢复")
		}
	} else {
		// 源文件还在，不要改名；等权限/存储池恢复后重新完整扫描即可解除保护。
		logf("ERROR", "曲库文件读取失败，已暂停自动写库："+err.Error()+"；请检查数据目录权限或存储池状态后重新完整扫描")
	}
	return Obj{"updated": 0, "tracks": Obj{}}
}

func saveDBUnlocked(db Obj) error {
	db["rev"] = time.Now().UnixMilli()
	db["updated"] = time.Now().Unix()
	b, err := json.Marshal(db)
	if err != nil {
		return err
	}
	return atomicWrite(dbFile, string(b))
}

// saveDB 落盘。调用方不能已持有 dbMu，否则会死锁。
func saveDB(db Obj) error {
	dbMu.Lock()
	defer dbMu.Unlock()
	return saveDBUnlocked(db)
}

func dbTracks(db Obj) Obj {
	if t, ok := db["tracks"].(Obj); ok {
		return t
	}
	return Obj{}
}

func cfgBool(cfg Obj, key string) bool {
	v, _ := cfg[key].(bool)
	return v
}

func cfgStr(cfg Obj, key string) string { return core.CfgStr(cfg, key) }

func cfgInt(cfg Obj, key string) int { return core.CfgInt(cfg, key) }

func musicDirs(cfg Obj) []string {
	var out []string
	switch v := cfg["music_dirs"].(type) {
	case []interface{}:
		for _, x := range v {
			if s, ok := x.(string); ok && strings.TrimSpace(s) != "" {
				out = append(out, s)
			}
		}
	case []string:
		out = v
	}
	return out
}

func excludeDirs(cfg Obj) map[string]bool {
	m := map[string]bool{}
	switch v := cfg["exclude_dirs"].(type) {
	case []interface{}:
		for _, x := range v {
			if s, ok := x.(string); ok {
				m[s] = true
			}
		}
	case []string:
		for _, s := range v {
			m[s] = true
		}
	}
	return m
}

func authOf(cfg Obj) (string, bool) {
	user := cfgStr(cfg, "username")
	if user == "" {
		user = "admin"
	}
	has := cfgStr(cfg, "access_token_hash") != "" || cfgStr(cfg, "access_token") != ""
	return user, has
}

// ---------------- 口令哈希 -------------
// config.json 里不再保存明文密码。格式：iter-sha256$轮数$盐$摘要。
// 注意这不是标准 PBKDF2-HMAC，而是「salt + 上一轮摘要」的 SHA256 迭代，
// 早期版本误用了 pbkdf2-sha256 这个前缀；新密码统一写 iter-sha256，
// 校验时两种前缀都接受，保证老配置仍能登录。
// 老配置（access_token 明文）仍可登录，登录成功后自动升级为哈希并清掉明文。

const passIters = 120000

func hashPassword(pw string) string {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		// 取不到随机数就退回时间戳，仍然不落明文
		copy(salt, []byte(fmt.Sprintf("%016d", time.Now().UnixNano())))
	}
	h := []byte(pw)
	saltB := salt
	for i := 0; i < passIters; i++ {
		sum := sha256.Sum256(append(saltB, h...))
		h = sum[:]
	}
	return fmt.Sprintf("iter-sha256$%d$%s$%s", passIters, hex.EncodeToString(salt),
		hex.EncodeToString(h))
}

func verifyPassword(stored, pw string) bool {
	if stored == "" {
		return false
	}
	parts := strings.Split(stored, "$")
	// 兼容旧前缀 pbkdf2-sha256（算法其实相同，只是名字误导）。
	if len(parts) != 4 || (parts[0] != "iter-sha256" && parts[0] != "pbkdf2-sha256") {
		// 老格式：明文
		return subtle.ConstantTimeCompare([]byte(stored), []byte(pw)) == 1
	}
	iters, err := strconv.Atoi(parts[1])
	if err != nil || iters <= 0 || iters > 1000000 {
		return false
	}
	salt, err := hex.DecodeString(parts[2])
	if err != nil {
		return false
	}
	want, err := hex.DecodeString(parts[3])
	if err != nil {
		return false
	}
	h := []byte(pw)
	for i := 0; i < iters; i++ {
		sum := sha256.Sum256(append(salt, h...))
		h = sum[:]
	}
	return subtle.ConstantTimeCompare(h, want) == 1
}

// passwordOK 校验口令；老明文配置也能通过。
func passwordOK(cfg Obj, pw string) bool {
	if h := cfgStr(cfg, "access_token_hash"); h != "" {
		return verifyPassword(h, pw)
	}
	return verifyPassword(cfgStr(cfg, "access_token"), pw)
}

// ---------------- 首次设置码 ----------------
// 没有密码时，任何人都能访问会暴露全部 API，而且第一次 POST /api/login 会被谁先看到
// 谁抢注管理员。这里在首次启动生成一个随机设置码，写到数据目录，必须带着它才能完成首次设置。

func setupCodePath() string { return filepath.Join(dataDir, "setup-code.txt") }

func ensureSetupCode() {
	cfg := loadConfig()
	if _, has := authOf(cfg); has {
		// 已有密码但设置码文件残留（上次删除失败）：主动清理，避免明文长期留存。
		if _, err := os.Stat(setupCodePath()); err == nil {
			if rmErr := os.Remove(setupCodePath()); rmErr != nil {
				logf("WARN", "清理残留设置码文件失败："+rmErr.Error())
			}
		}
		return
	}
	if cfgStr(cfg, "setup_code_hash") != "" {
		if _, err := os.Stat(setupCodePath()); err == nil {
			return
		}
	}
	raw := make([]byte, 12)
	if _, err := rand.Read(raw); err != nil {
		logf("ERROR", "生成首次设置码失败："+err.Error())
		return
	}
	code := fmt.Sprintf("%08d", binary.BigEndian.Uint32(raw[:4])%100000000)
	cfg["setup_code_hash"] = hashPassword(code)
	if err := saveConfig(cfg); err != nil {
		logf("ERROR", "保存首次设置码失败："+err.Error())
		return
	}
	_ = os.WriteFile(setupCodePath(), []byte("首次设置码："+code+"\n用于第一次设置管理员密码，设置完成后本文件会自动删除。\n"), 0o600)
	logf("INFO", "首次启动：请在登录页输入设置码（见 "+setupCodePath()+"）完成管理员账号设置")
}

func setupCodeOK(cfg Obj, code string) bool {
	h := cfgStr(cfg, "setup_code_hash")
	if h == "" || strings.TrimSpace(code) == "" {
		return false
	}
	return verifyPassword(h, strings.TrimSpace(code))
}

func clearSetupCode(cfg Obj) {
	delete(cfg, "setup_code_hash")
	_ = os.Remove(setupCodePath())
}

// setupMu 串行化首次管理员设置，避免两个持有同一设置码的并发请求都通过校验、
// 后写覆盖先写。
var setupMu sync.Mutex

// ConsumeSetupCode 原子完成首次设置：在锁内重新读取配置并校验设置码（一次性消费），
// 写入账号密码，保存成功后再删除设置码文件。
//   - 返回 ok=false 且 err=nil：设置码不对，或已被别人抢先设置；
//   - 返回 err!=nil：保存失败，此时磁盘上的哈希与文件都还在，可以重试（不会卡死）。
func ConsumeSetupCode(code, username, password string) (bool, error) {
	setupMu.Lock()
	defer setupMu.Unlock()
	cfgMu.Lock()
	defer cfgMu.Unlock()
	cfg := loadConfig()
	if _, has := authOf(cfg); has {
		return false, nil // 已经设置过密码，拒绝第二个请求覆盖
	}
	if !setupCodeOK(cfg, code) {
		return false, nil
	}
	if strings.TrimSpace(username) != "" {
		cfg["username"] = strings.TrimSpace(username)
	}
	setPassword(cfg, password)
	delete(cfg, "setup_code_hash")
	if err := saveConfig(cfg); err != nil {
		return false, err // 不删文件、不删磁盘哈希，允许重试
	}
	if err := os.Remove(setupCodePath()); err != nil && !os.IsNotExist(err) {
		logf("WARN", "首次设置码文件删除失败（设置码已失效）："+err.Error())
	}
	return true, nil
}

// upgradePassword 把明文/新口令统一写成哈希。
func setPassword(cfg Obj, pw string) {
	cfg["access_token_hash"] = hashPassword(pw)
	delete(cfg, "access_token")
}

// ---------------- 备份 ----------------

const backupKeepDirs = 10

// backupMu 串行化「新建备份目录 + 清理旧目录」。并发任务若在同一秒创建目录
// 会拿到同一个名字、互相覆盖备份；清理旧目录也可能删掉另一任务正在写入的目录。
var backupMu sync.Mutex

func newBackupDir() string {
	backupMu.Lock()
	defer backupMu.Unlock()
	_ = os.MkdirAll(backupRoot, 0o755)
	d := filepath.Join(backupRoot, time.Now().Format("20060102-150405"))
	for i := 0; ; i++ {
		if _, err := os.Stat(d); os.IsNotExist(err) {
			break
		}
		d = filepath.Join(backupRoot, time.Now().Format("20060102-150405")+fmt.Sprintf("-%d", i+1))
	}
	_ = os.MkdirAll(d, 0o755)
	entries, err := os.ReadDir(backupRoot)
	if err == nil {
		var names []string
		for _, e := range entries {
			if e.IsDir() {
				names = append(names, e.Name())
			}
		}
		sort.Strings(names)
		if len(names) > backupKeepDirs {
			for _, n := range names[:len(names)-backupKeepDirs] {
				_ = os.RemoveAll(filepath.Join(backupRoot, n))
			}
		}
	}
	return d
}

func backupFile(path, backupDir string) (string, error) {
	if backupDir == "" {
		return "", nil
	}
	// 把绝对/相对路径压平成单个安全文件名：Linux 的 /、Windows 的 \ 都替换，
	// 盘符冒号（C:\...）也要去掉，否则 os.WriteFile 会因非法字符失败，导致
	// 开启备份后所有写入都「无备份」。
	rel := filepath.ToSlash(path)
	rel = strings.TrimLeft(rel, "/")
	rel = strings.ReplaceAll(rel, "/", "__")
	rel = strings.ReplaceAll(rel, ":", "_")
	// 目录穿越防护：备份文件名只允许落在 backupDir 内。
	rel = filepath.Base(rel)
	dest := filepath.Join(backupDir, rel)
	_ = os.MkdirAll(filepath.Dir(dest), 0o755)
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return dest, os.WriteFile(dest, data, 0o644)
}
