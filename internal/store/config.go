package store

// 配置与数据目录：与 Python 版共用同一套 config.json / tracks.json，
// 所以曲库、备份、人工标记在切到 Go 版之后都能直接沿用。

import (
	"bytes"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

var (
	dataDir    string
	logFile    string
	configFile string
	dbFile     string
	muFS       sync.Mutex
)

var audioExt = map[string]bool{
	".flac": true, ".mp3": true, ".m4a": true, ".ogg": true,
	".opus": true, ".wav": true, ".ape": true, ".wma": true,
	".dsf": true, ".dff": true,
}

type Obj = core.Obj

func initPaths() {
	if v := os.Getenv("TRIM_PKGVAR"); v != "" {
		dataDir = v
	} else {
		exe, _ := os.Executable()
		dataDir = filepath.Join(filepath.Dir(exe), "data")
	}
	logFile = filepath.Join(dataDir, "MusicLibDoc.log")
	configFile = filepath.Join(dataDir, "config.json")
	dbFile = filepath.Join(dataDir, "tracks.json")
	configCorrupt.Store(false)
	configCorruptBackup.Store("")
	configSnapshotted.Store(false)
	resetConfigCache()
	closeLogSink()
}

// 日志改成「攒够再写」。
//
// 旧实现每条日志 open/write/close 一次：正常态写得不多，但任务/异常时
// 密集写入会把数据目录所在磁盘反复唤醒。这里先把行攒在内存，
// 每 15 秒或攒够 8KB 才落一次文件，WARN/ERROR 仍然立即落盘，
// 保证排障时关键行不会卡在缓冲里。
//
// 不长期持有文件句柄：Windows 上句柄不关会让目录删不掉（测试用临时目录
// 会直接报错），而且句柄常驻对减少唤醒没有额外收益——真正省的是写入次数。
var (
	logMu      sync.Mutex
	logBuf     bytes.Buffer
	logFlushAt time.Time
)

const (
	logFlushInterval = 15 * time.Second
	logFlushBytes    = 8 << 10
)

func flushLogLocked() {
	if logBuf.Len() == 0 {
		logFlushAt = time.Now().Add(logFlushInterval)
		return
	}
	if logFile == "" {
		logBuf.Reset()
		return
	}
	f, err := os.OpenFile(logFile, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600) // #nosec G304 -- logFile 是进程启动时确定的私有数据目录常量
	if err != nil {
		// 写不了就丢掉这批，避免内存里无限堆积；下次照样能写。
		logBuf.Reset()
		return
	}
	_, _ = f.Write(logBuf.Bytes())
	_ = f.Close()
	logBuf.Reset()
	logFlushAt = time.Now().Add(logFlushInterval)
}

// closeLogSink 落盘并清空日志缓冲，供 initPaths（测试切换数据目录）与退出时调用。
func closeLogSink() {
	logMu.Lock()
	defer logMu.Unlock()
	flushLogLocked()
}

// SyncLogs 主动把日志缓冲刷到文件。进程正常结束前调用一次即可。
func SyncLogs() {
	logMu.Lock()
	flushLogLocked()
	logMu.Unlock()
}

func logf(level, msg string) {
	line := fmt.Sprintf("[%s] [%s] %s\n", time.Now().Format("2006-01-02 15:04:05"), level, msg)
	logMu.Lock()
	defer logMu.Unlock()
	logBuf.WriteString(line)
	// WARN/ERROR 立刻落盘；其余按时间或缓冲水位批量刷。
	if level == "WARN" || level == "ERROR" || time.Now().After(logFlushAt) || logBuf.Len() >= logFlushBytes {
		flushLogLocked()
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
		"min_match_score":        65,
		"skip_hidden":            true,
		"scan_workers":           0,
		"exclude_dirs":           []interface{}{"@eaDir", ".@__thumb", "#recycle", "@Recycle", "lost+found"},
		"rename_audio_with_lrc":  false,
		"write_instrumental_lrc": true,
		"tag_write":              false, // 刮削时是否把元数据（封面/标题/专辑等）写回音频文件；默认 false，保持存量行为
		"existing_compare":       "auto",
		"username":               "admin",
		"gateway_admins":         []interface{}{},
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
	// gateway_admins：飞牛网关管理员白名单。值为 X-Trim-Userid 或
	// X-Trim-Username，二者任一匹配即可；空列表表示只认 X-Trim-Isadmin。
	if v, ok := body["gateway_admins"]; ok {
		var list []interface{}
		for _, s := range core.ParseStringList(v) {
			s = strings.TrimSpace(s)
			if s == "" || len(s) > 128 {
				continue
			}
			list = append(list, s)
			if len(list) >= 100 {
				break
			}
		}
		out["gateway_admins"] = list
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
	for _, k := range []string{"rename_audio_with_lrc", "skip_hidden", "write_instrumental_lrc", "tag_write"} {
		if b, ok := body[k].(bool); ok {
			out[k] = b
		}
	}
	// scan_workers 是设置页的扫描并发字段。之前白名单漏掉它，前端提交
	// 的 1-8 会被静默丢弃：点保存看似成功，重新打开仍是默认 4。
	// 0 保留为「按默认 4 处理」，与 defaultConfig / scan_library 一致。
	if v, ok := body["scan_workers"]; ok {
		if n := int(core.NumOr(v, 0)); n >= 0 && n <= 8 {
			out["scan_workers"] = n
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
		if _, ok := raw["interval_minutes"]; ok {
			interval := int(core.NumOr(raw["interval_minutes"], 60))
			if interval < 5 {
				interval = 5
			}
			if interval > 1440 {
				interval = 1440
			}
			a["interval_minutes"] = interval
		}
		if _, ok := raw["max_batch"]; ok {
			batch := int(core.NumOr(raw["max_batch"], 200))
			if batch < 1 {
				batch = 1
			}
			if batch > 1000 {
				batch = 1000
			}
			a["max_batch"] = batch
		}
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
		if _, ok := raw["email_port"]; ok {
			port := int(core.NumOr(raw["email_port"], 465))
			if port < 1 || port > 65535 {
				port = 465
			}
			n["email_port"] = port
		}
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
	if cfg, ok := cachedConfig(); ok {
		return cfg
	}
	cfg := readConfigFromDisk()
	storeConfigCache(cfg)
	// 返回深拷贝：调用方常拿 LoadConfig 的结果就地改字段再 SaveConfig，
	// 直接返回缓存对象会让这些改动悄悄污染缓存。
	return cloneCfg(cfg)
}

// ---------------- 配置缓存 ----------------
//
// 为什么要有：/api/health 被前端轮询、鉴权、watch 的 30 秒自检、任务线程
// 都会 LoadConfig；每次都真读一遍 config.json，在机械盘/休眠唤醒场景下等于
// 持续产生块层 IO。这里缓存解析结果，命中时零文件读取。
//
// 一致性：每次命中前先 stat 一次（只碰 inode，不读数据块），mtime/size 变了
// 就重读，所以外部手工改文件、配置被写坏都能立刻发现；SaveConfig 成功后
// 还会显式作废缓存，本进程写的改动下一刻就生效。

type configCacheEntry struct {
	path string
	sig  string // mtime+size；文件不存在时为空串
	cfg  Obj
}

var (
	cfgCacheMu sync.Mutex
	cfgCache   *configCacheEntry
)

func configFileSig() string {
	info, err := os.Stat(configFile)
	if err != nil {
		return ""
	}
	return strconv.FormatInt(info.ModTime().UnixNano(), 10) + ":" + strconv.FormatInt(info.Size(), 10)
}

func cachedConfig() (Obj, bool) {
	cfgCacheMu.Lock()
	defer cfgCacheMu.Unlock()
	e := cfgCache
	if e == nil || e.path != configFile || configFileSig() != e.sig {
		return nil, false
	}
	return cloneCfg(e.cfg), true
}

func storeConfigCache(cfg Obj) {
	cfgCacheMu.Lock()
	cfgCache = &configCacheEntry{
		path: configFile,
		sig:  configFileSig(),
		cfg:  cfg,
	}
	cfgCacheMu.Unlock()
}

func resetConfigCache() {
	cfgCacheMu.Lock()
	cfgCache = nil
	cfgCacheMu.Unlock()
}

// cloneCfg 深拷贝配置。类型保持原样（不走 JSON 往返），避免把整数变成 float64。
func cloneCfg(src Obj) Obj {
	out := make(Obj, len(src))
	for k, v := range src {
		out[k] = cloneCfgValue(v)
	}
	return out
}

func cloneCfgValue(v interface{}) interface{} {
	switch t := v.(type) {
	case map[string]interface{}:
		return cloneCfg(t)
	case []interface{}:
		out := make([]interface{}, len(t))
		for i, e := range t {
			out[i] = cloneCfgValue(e)
		}
		return out
	case []string:
		out := make([]string, len(t))
		copy(out, t)
		return out
	default:
		return v
	}
}

func readConfigFromDisk() Obj {
	cfg := defaultConfig()
	b, err := os.ReadFile(configFile) // #nosec G304 -- configFile 是固定私有数据目录下的配置文件
	if err == nil {
		var stored Obj
		if json.Unmarshal(b, &stored) == nil {
			cfg = mergeObj(cfg, stored)
			// 2.3.02 起备份体系下线：老版本 config.json 里的 auto_backup / backup_mode
			// 直接丢弃，不再随保存写回，也不让前端看到已经不存在的开关。
			delete(cfg, "auto_backup")
			delete(cfg, "backup_mode")
			// 进程启动后的第一次成功读取留一份有效快照，供配置损坏时恢复。
			// 不能每次 LoadConfig 都写：登录失败计数等路径会频繁读配置。
			if len(b) > 0 && configSnapshotted.CompareAndSwap(false, true) {
				if snapErr := atomicWriteMode(configFile+".lastgood", string(b), 0o600); snapErr != nil {
					Logf("WARN", "配置有效快照写入失败："+snapErr.Error())
				}
			}
		} else {
			// 损坏的 config.json 不能静默回退默认值：否则用户会以为设置丢了，
			// 下一次保存还会把损坏内容直接覆盖。先留一份带时间戳的副本，并把
			// 损坏状态显式暴露给 HTTP 层，恢复前拒绝首设流程。
			backup := fmt.Sprintf("%s.corrupt-%d", configFile, time.Now().Unix())
			configCorrupt.Store(true)
			configCorruptBackup.Store("")
			if renameErr := os.Rename(configFile, backup); renameErr != nil {
				Logf("WARN", "配置文件损坏且备份失败："+renameErr.Error())
			} else {
				configCorruptBackup.Store(backup)
				Logf("WARN", "配置文件损坏，已备份到 "+backup+"，本次使用默认配置")
			}
		}
	} else if !os.IsNotExist(err) {
		Logf("WARN", "读取配置文件失败："+err.Error())
	}
	return cfg
}

// configCorrupt 表示 config.json 解析失败、已被改名备份。此时内存里是默认
// 配置（没有管理员凭据），必须把状态暴露给 UI，并在恢复前拒绝首设，否则
// 用户会以为设置和账号被重置，重新设置还会覆盖掉可恢复的备份。
var (
	configCorrupt       atomic.Bool
	configCorruptBackup atomic.Value // string
	configSnapshotted   atomic.Bool
)

// ConfigCorrupt 供 HTTP 层判断配置是否处于损坏保护状态。
func ConfigCorrupt() bool { return configCorrupt.Load() }

// ConfigCorruptBackup 返回最近一次损坏备份的绝对路径；备份失败时为空。
func ConfigCorruptBackup() string {
	if v, ok := configCorruptBackup.Load().(string); ok {
		return v
	}
	return ""
}

// ConfigRestoreCandidate 返回默认恢复来源：优先最后一份有效快照，其次损坏备份。
// 损坏备份本身通常不是有效 JSON，需要用户手工修复后才能作为恢复源。
func ConfigRestoreCandidate() string {
	lastGood := configFile + ".lastgood"
	if st, err := os.Stat(lastGood); err == nil && st.Size() > 0 {
		return lastGood
	}
	if p := ConfigCorruptBackup(); p != "" {
		return p
	}
	return ""
}

// RestoreConfigBackup 从 lastgood 或 .corrupt 备份恢复配置。恢复源必须是
// 有效 JSON，且只允许这两个固定位置，避免把任意文件读成配置。
func RestoreConfigBackup(source string) (string, error) {
	cfgMu.Lock()
	defer cfgMu.Unlock()

	lastGood := configFile + ".lastgood"
	corrupt := ConfigCorruptBackup()
	var src string
	switch source {
	case "", "lastgood":
		src = lastGood
		if st, err := os.Stat(src); err != nil || st.Size() == 0 {
			if corrupt == "" {
				return "", fmt.Errorf("没有可用的配置备份")
			}
			src = corrupt
		}
	case "corrupt":
		src = corrupt
		if src == "" {
			return "", fmt.Errorf("没有配置损坏备份")
		}
	default:
		return "", fmt.Errorf("未知的恢复来源：%s", source)
	}

	b, err := os.ReadFile(src) // #nosec G304 -- src 只可能是 config.json.lastgood 或受控的 .corrupt 路径
	if err != nil {
		return "", fmt.Errorf("读取恢复源失败：%w", err)
	}
	var parsed Obj
	if err := json.Unmarshal(b, &parsed); err != nil {
		return "", fmt.Errorf("恢复源不是有效 JSON（%s），请先手工修复后再恢复", filepath.Base(src))
	}
	if len(parsed) == 0 {
		return "", fmt.Errorf("恢复源是空配置，已拒绝覆盖")
	}
	if err := atomicWriteMode(configFile, string(b), 0o600); err != nil {
		return "", fmt.Errorf("写回配置失败：%w", err)
	}
	configCorrupt.Store(false)
	configCorruptBackup.Store("")
	configSnapshotted.Store(true)
	Logf("INFO", "配置已从备份恢复："+src)
	return src, nil
}

func atomicWrite(path, data string) error {
	return atomicWriteMode(path, data, 0o644)
}

func syncDirBestEffort(path string) {
	d, err := os.Open(path) // #nosec G304 -- path 是调用方刚写入文件的父目录，仅用于目录 fsync
	if err != nil {
		return
	}
	_ = d.Sync() // 目录 fsync 在部分文件系统不可用，失败不影响写入结果
	_ = d.Close()
}

// atomicWriteMode 允许调用方为含敏感字段的文件指定更严格权限；
// config.json 里有 Cookie、SMTP 密码和企业微信 Webhook，必须是 0600。
func atomicWriteMode(path, data string, mode os.FileMode) error {
	muFS.Lock()
	defer muFS.Unlock()
	tmp := fmt.Sprintf("%s.%d.tmp", path, time.Now().UnixNano())
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, mode) // #nosec G304 -- tmp 由 path 同目录固定后缀生成
	if err != nil {
		return err
	}
	if _, err := f.WriteString(data); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	// chmod 在 exFAT/NTFS/SMB/CIFS 上可能返回 EPERM/EOPNOTSUPP；权限没设上
	// 不应该让整个保存失败（旧代码失败即删临时文件，配置/歌词会写不进去）。
	_ = f.Chmod(mode)
	// rename 前把文件内容刷到磁盘；目录 fsync 放在 rename 之后 best-effort。
	_ = f.Sync()
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	// 应用账号（或 root）在用户曲库新建的 .lrc 不能改变原文件属主；保留原文件
	// 所有者，新建文件则继承父目录所有者（无法获取时静默跳过）。
	PreserveOwner(tmp, path)
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	syncDirBestEffort(filepath.Dir(path))
	return nil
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
	// 数据目录被外部清理/迁移后，保存配置不应因为父目录消失而失败；
	// 这里补一次 MkdirAll，权限沿用数据目录的 0750。
	if err := os.MkdirAll(filepath.Dir(configFile), 0o750); err != nil {
		return err
	}
	// 目录写权限自检按 music_dirs 变化触发：先取旧配置的目录签名，写成功后
	// 对比，变了才在后台补一轮探测（没变就不产生任何额外磁盘 IO）。
	prevSig := musicDirsSignature(cachedConfigOrLoad())
	if err := atomicWriteMode(configFile, string(b), 0o600); err != nil {
		return err
	}
	// 写成功就把缓存作废，下一次 LoadConfig 直接读到新内容。
	resetConfigCache()
	maybeReprobeMusicDirsBySig(prevSig, cfg)
	return nil
}

// cachedConfigOrLoad 取当前配置（优先缓存，未命中落盘读一次）；仅用于
// saveConfig 前后的目录签名对比，保存是低频操作，多一次读取可忽略。
func cachedConfigOrLoad() Obj {
	if cfg, ok := cachedConfig(); ok {
		return cfg
	}
	return loadConfig()
}

// maybeReprobeMusicDirsBySig 上一轮签名与本次不同时后台重探测。
func maybeReprobeMusicDirsBySig(prevSig string, cfg Obj) {
	if prevSig == musicDirsSignature(cfg) {
		return
	}
	maybeReprobeMusicDirs()
}

// dbCorrupt 表示 tracks.json 读取/解析失败。此时内存里是空库，必须禁止
// 任何自动写盘，否则下一次扫描/保存会把损坏文件覆盖成空库，用户数据永久丢失。
var dbCorrupt atomic.Bool

// DBCorrupt 供上层判断曲库是否处于损坏保护状态。
func DBCorrupt() bool { return dbCorrupt.Load() }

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
		b, err = os.ReadFile(dbFile) // #nosec G304 -- dbFile 是固定私有数据目录下的曲库数据库路径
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
// 新格式：pbkdf2-hmac-sha256$600000$盐$摘要，标准 PBKDF2-HMAC-SHA256。
// 旧配置兼容 iter-sha256 / pbkdf2-sha256（早期误用前缀，算法其实是
// 「salt + 上一轮摘要」的 SHA256 迭代），登录成功后自动升级。

const (
	passIters    = 120000
	pbkdf2Iters  = 600000
	pbkdf2KeyLen = 32
)

func hashPassword(pw string) string {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		// 取不到随机数就退回时间戳，仍然不落明文
		copy(salt, []byte(fmt.Sprintf("%016d", time.Now().UnixNano())))
	}
	key, err := pbkdf2.Key(sha256.New, pw, salt, pbkdf2Iters, pbkdf2KeyLen)
	if err != nil {
		// 理论上不会失败；失败时退回旧算法，至少不把密码写成空。
		return hashPasswordLegacy(pw)
	}
	return fmt.Sprintf("pbkdf2-hmac-sha256$%d$%s$%s", pbkdf2Iters,
		hex.EncodeToString(salt), hex.EncodeToString(key))
}

func hashPasswordLegacy(pw string) string {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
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
	if len(parts) == 4 && parts[0] == "pbkdf2-hmac-sha256" {
		iters, err := strconv.Atoi(parts[1])
		if err != nil || iters <= 0 || iters > 2000000 {
			return false
		}
		salt, err := hex.DecodeString(parts[2])
		if err != nil {
			return false
		}
		want, err := hex.DecodeString(parts[3])
		if err != nil || len(want) == 0 {
			return false
		}
		got, err := pbkdf2.Key(sha256.New, pw, salt, iters, len(want))
		if err != nil {
			return false
		}
		return subtle.ConstantTimeCompare(got, want) == 1
	}
	// 兼容旧前缀 iter-sha256 / pbkdf2-sha256（算法相同，只是名字误导）。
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

// PasswordHashNeedsUpgrade 判断当前保存的口令是否需要换成标准 PBKDF2。
func passwordHashNeedsUpgrade(cfg Obj) bool {
	h := cfgStr(cfg, "access_token_hash")
	if h == "" {
		return cfgStr(cfg, "access_token") != ""
	}
	return !strings.HasPrefix(h, "pbkdf2-hmac-sha256$")
}

// passwordOK 校验口令；老明文配置也能通过。
func passwordOK(cfg Obj, pw string) bool {
	if h := cfgStr(cfg, "access_token_hash"); h != "" {
		return verifyPassword(h, pw)
	}
	return verifyPassword(cfgStr(cfg, "access_token"), pw)
}

// ---------------- 首次设置码 ----------------
// 首次设置：install wizard 已删，改为 Web 首次设置页。但服务监听在 0.0.0.0，
// 没有设置码时同一局域网内任何人都能在主人打开页面前抢注管理员（AUTH-01）。
// 因此没有管理员凭据时在数据目录生成一次性设置码 setup-code.txt（0600，仅本机
// 可读），首设请求必须带上它；设置成功后立即删除该文件。

const setupCodeLen = 10

// setupCodeAlphabet 长度取 32（2 的幂），按字节取模不会引入偏差；
// 同时去掉了 0/O、1/I 这类容易抄错的字符。
const setupCodeAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"

func setupCodePath() string { return filepath.Join(dataDir, "setup-code.txt") }

func removeSetupCodeFile() { _ = os.Remove(setupCodePath()) }

func randomSetupCode() string {
	b := make([]byte, setupCodeLen)
	if _, err := rand.Read(b); err != nil {
		// 取不到系统随机数时退回时间戳摘要，仍是一次性且不可预测的值
		sum := sha256.Sum256([]byte(fmt.Sprintf("%d-%d", time.Now().UnixNano(), os.Getpid())))
		copy(b, sum[:])
	}
	out := make([]byte, setupCodeLen)
	for i, v := range b {
		out[i] = setupCodeAlphabet[int(v)%len(setupCodeAlphabet)]
	}
	return string(out)
}

// ensureSetupCode 由启动流程显式调用：没有管理员凭据就保证设置码文件存在，
// 已有凭据则清理残留。不要在 loadConfig 里做这件事——读配置不能有副作用。
func ensureSetupCode() {
	cfg := loadConfig()
	if _, has := authOf(cfg); has {
		removeSetupCodeFile()
		return
	}
	if b, err := os.ReadFile(setupCodePath()); err == nil && strings.TrimSpace(string(b)) != "" {
		return
	}
	_ = atomicWriteMode(setupCodePath(), randomSetupCode()+"\n", 0o600)
}

// ---------------- 默认管理员与一次性初始密码 ----------------
// 首次启动不再让用户在网页上自设密码，而是直接生成内置账号 admin 的随机
// 初始密码，显示在首次登录页；登录后必须改密才能使用。初始密码同时落盘
// 到 0600 的 initial-password.txt，供局域网直连或网关入口读取。

const initialPasswordLen = 12

func initialPasswordPath() string { return filepath.Join(dataDir, "initial-password.txt") }

func randomInitialPassword() string {
	b := make([]byte, initialPasswordLen)
	if _, err := rand.Read(b); err != nil {
		sum := sha256.Sum256([]byte(fmt.Sprintf("%d-%d", time.Now().UnixNano(), os.Getpid())))
		copy(b, sum[:])
	}
	out := make([]byte, initialPasswordLen)
	for i, v := range b {
		out[i] = setupCodeAlphabet[int(v)%len(setupCodeAlphabet)]
	}
	return string(out)
}

func mustChangePassword(cfg Obj) bool {
	switch v := cfg["must_change_password"].(type) {
	case bool:
		return v
	case string:
		s := strings.ToLower(strings.TrimSpace(v))
		return s == "1" || s == "true" || s == "yes" || s == "on"
	case float64:
		return v != 0
	}
	return false
}

// ensureInitialAuth 在没有任何管理员凭据时创建内置 admin 账号和一次性随机
// 初始密码，并把密码写入 0600 文件。已有凭据时只清理过期的初始密码文件。
// 返回当前可用初始密码和本次是否新建了凭据。
func ensureInitialAuth() (string, bool) {
	cfg := loadConfig()
	if _, has := authOf(cfg); has {
		if mustChangePassword(cfg) {
			if pw := readInitialPassword(); pw != "" {
				return pw, false
			}
			// 标记还在但文件丢了（升级或误删）：重新生成一个，避免用户被锁死。
			pw := randomInitialPassword()
			cfg["username"] = "admin"
			cfg["must_change_password"] = true
			setPassword(cfg, pw)
			if err := saveConfig(cfg); err != nil {
				logf("WARN", "生成初始密码失败："+err.Error())
				return "", false
			}
			_ = atomicWriteMode(initialPasswordPath(), pw+"\n", 0o600)
			return pw, true
		}
		removeInitialPasswordFile()
		return "", false
	}
	pw := randomInitialPassword()
	cfg["username"] = "admin"
	cfg["must_change_password"] = true
	setPassword(cfg, pw)
	clearSetupCode(cfg)
	if err := saveConfig(cfg); err != nil {
		logf("WARN", "创建默认管理员失败："+err.Error())
		return "", false
	}
	if err := atomicWriteMode(initialPasswordPath(), pw+"\n", 0o600); err != nil {
		logf("WARN", "初始密码文件写入失败："+err.Error())
	}
	removeSetupCodeFile()
	return pw, true
}

func readInitialPassword() string {
	b, err := os.ReadFile(initialPasswordPath())
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func removeInitialPasswordFile() { _ = os.Remove(initialPasswordPath()) }

func readSetupCode() string {
	b, err := os.ReadFile(setupCodePath())
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// setupCodeOK 常量时间比较首设设置码。文件不存在或内容为空时一律返回 false，
// 保证「没有设置码」不会被空串绕过。
func setupCodeOK(code string) bool {
	code = strings.TrimSpace(code)
	if code == "" {
		return false
	}
	want := readSetupCode()
	if want == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(want), []byte(code)) == 1
}

func clearSetupCode(cfg Obj) {
	delete(cfg, "setup_code_hash")
	removeSetupCodeFile()
}

// upgradePassword 把明文/新口令统一写成哈希。
func setPassword(cfg Obj, pw string) {
	cfg["access_token_hash"] = hashPassword(pw)
	delete(cfg, "access_token")
}
