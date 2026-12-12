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
	"errors"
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
	"github.com/fanyan1026/MusicLibDoc/internal/envkeys"
	"github.com/fanyan1026/MusicLibDoc/internal/tagio"
)

var (
	dataDir    string
	logFile    string
	configFile string
	dbFile     string
	muFS       sync.Mutex
)

// 扫描准入的唯一真源在 tagio.Caps；这里只保留派生副本，供 store 内部判断。
var audioExt = tagio.ScanExtensions()

type Obj = core.Obj

// ReplaceObj 标记「整表替换」的嵌套对象补丁：MergeObj 遇到它时不再逐键递归合并，
// 而是用补丁里的内容覆盖旧对象。地区类别表这类「删掉一行就是真删掉」的映射表要用它，
// 否则 patch 里没出现的旧键会被 MergeObj 原样保留，用户清空后刷新又长回来。
//
// 注意它是定义类型，不是 Obj 的别名：SanitizeConfigPatch 的返回值必须再经过
// MergeObj 才会变回 Obj。直接对未合并的补丁做 .(Obj) 断言会失败并拿到空映射。
type ReplaceObj map[string]interface{}

func InitPaths() {
	if v := os.Getenv(envkeys.TrimPkgVar); v != "" {
		dataDir = v
	} else {
		exe, _ := os.Executable()
		dataDir = filepath.Join(filepath.Dir(exe), "data")
	}
	logFile = filepath.Join(dataDir, "MusicLibDoc.log")
	configFile = filepath.Join(dataDir, "config.json")
	dbFile = filepath.Join(dataDir, "tracks.json")
	// 路径变了，旧的曲库实现（以及它的 SQLite 连接）必须弃用，
	// 否则测试改写 dbFile 之后还会继续读到上一个临时目录。
	ResetRepo()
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

func Logf(level, msg string) {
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
		"music_dirs":     []interface{}{},
		"providers":      Obj{"lrclib": true, "netease": true, "qq": true},
		"cookies":        Obj{"netease": "", "qq": ""},
		"artist_aliases": []interface{}{},
		// 歌手分组是否自动套用内置别名清单（中文名/英文名/拼音归到同一位）。
		// 缺省开启；用户显式关掉时必须能存下来，否则每次保存又被默认值盖回去。
		"artist_alias_seed":        true,
		"net":                      Obj{"prefer_ipv4": true, "proxy": ""},
		"lrclib":                   Obj{"contact": "", "app_id": ""},
		"min_match_score":          65,
		"skip_hidden":              true,
		"scan_workers":             0,
		"exclude_dirs":             []interface{}{"@eaDir", ".@__thumb", "#recycle", "@Recycle", "lost+found"},
		"rename_audio_with_lrc":    false,
		"verify_skip_instrumental": true,
		"write_instrumental_lrc":   true,
		"tag_write":                false, // 刮削时是否把元数据（封面/标题/专辑等）写回音频文件；默认 false，保持存量行为
		"existing_compare":         "auto",
		"username":                 "admin",
		"gateway_admins":           []interface{}{},
		"access_token":             "",
		"access_token_hash":        "",
		"jobs":                     Obj{"max_parallel": 3},
		"auto_scrape":              Obj{"enabled": false, "max_batch": 200, "last_run": 0, "last_status": "", "last_summary": ""},
		"watch":                    Obj{"enabled": true, "debounce_seconds": 30},
		// 自动整理入库（P1 只做只读预览）：待整理目录、目标根、命名模板、
		// 分类规则表与覆盖策略。enabled 目前不影响行为，留给执行阶段。
		"organize": Obj{
			"enabled":   false,
			"inbox":     "",
			"root":      "",
			"template":  "{分类}/{专辑艺人}/{年} - {专辑}/{碟盘}/{曲号:02} - {歌名}",
			"overwrite": "quality",
			// 内置四类：华语 / 日韩 / 欧美 / 其它。字形兜底让新艺人先有地方落，
			// 用户可以在设置里改成自己库里的目录名或再加类别。
			"categories": []interface{}{
				Obj{"dir": "华语", "keywords": []interface{}{"mandopop", "cantopop", "国语", "华语", "粤语", "中文"}, "script": "han"},
				Obj{"dir": "日韩", "keywords": []interface{}{"jpop", "kpop", "j-rock", "k-rock"}, "script": "kana"},
				Obj{"dir": "欧美", "keywords": []interface{}{"pop", "rock", "jazz", "classical", "electronic", "country", "folk", "hiphop", "rnb"}, "script": "latin"},
				Obj{"dir": "其它"},
			},
			"delete_source": true,
			// 自动入库：后台定时把「识别完整、无同名冲突」的文件直接落位；
			// 开关默认关闭，delay 是文件写入后至少静置多少秒才搬（防下载器还在写）。
			"auto_ingest":       false,
			"auto_ingest_delay": 120,
			// 自动入库前是否完整解码一遍（调用系统 ffmpeg）。
			// 飞牛自带 ffmpeg；没有时自动入库会停下来等配置，而不是冒险搬半成品。
			"verify_integrity": true,
			"ffmpeg_path":      "",
			// 复用库里已有的同专辑目录（只差年份写法），避免一张专辑被拆成两个目录。
			"reuse_album_dir": true,
			// 分类层靠地区时，国家码 → 分类目录的映射。
			// 只影响「库里没有的新艺人」怎么落位，库里已有的目录永远优先。
			"regions": Obj{
				"enabled": true,
				// 内置国家码：华语 / 日韩 / 欧美都在，剩下的落「其它」。
				// 用户库里叫别的名字时，由 regions.dirs 决定真实目录名。
				"map": Obj{
					"CN": "华语", "HK": "华语", "TW": "华语", "MO": "华语",
					"JP": "日韩", "KR": "日韩", "KP": "日韩",
					"US": "欧美", "GB": "欧美", "CA": "欧美", "AU": "欧美", "NZ": "欧美", "IE": "欧美",
					"FR": "欧美", "DE": "欧美", "IT": "欧美", "ES": "欧美", "PT": "欧美", "NL": "欧美",
					"BE": "欧美", "CH": "欧美", "AT": "欧美", "SE": "欧美", "NO": "欧美", "DK": "欧美",
					"FI": "欧美", "PL": "欧美", "RU": "欧美", "GR": "欧美", "CZ": "欧美",
					// 中东：按用户口径一并归欧美。
					"TR": "欧美", "IL": "欧美", "SA": "欧美", "AE": "欧美", "QA": "欧美", "KW": "欧美",
					"BH": "欧美", "OM": "欧美", "JO": "欧美", "LB": "欧美", "IQ": "欧美", "IR": "欧美",
					"EG": "欧美", "MA": "欧美", "DZ": "欧美", "TN": "欧美",
					// 拉美：同样归欧美。
					"BR": "欧美", "MX": "欧美", "AR": "欧美", "CL": "欧美", "CO": "欧美", "PE": "欧美",
					"VE": "欧美", "UY": "欧美", "EC": "欧美", "BO": "欧美", "PY": "欧美", "CR": "欧美",
					"CU": "欧美", "DO": "欧美", "PA": "欧美", "GT": "欧美", "SV": "欧美", "HN": "欧美",
					"NI": "欧美", "TT": "欧美",
				},
				"default": "其它",
				// 标准分类名 → 库里实际目录名。库里把华语那层叫「国语」「中文歌手」时，
				// 在这里固定下来，规则和地区映射里的「华语」都会换成那个目录名。
				"dirs": Obj{},
				// 手工归类：艺人 → 类别。用户在「地区分配表」里改一条就写到这里，
				// 优先级高于识别结果，用来纠正识别错的人。
				"manual": Obj{},
				// 用户点过「忘记」的本地清单艺人：下次读缓存不再回补这些条目。
				"skip": []interface{}{},
				// 细分层：地区下面再按性别/组合分一层，只对库里没有的新艺人生效。
				// mode=auto 表示跟着库里已有结构走：平三层库保持平，
				// 已经细分过的分类才给新艺人补一层。
				"split": Obj{"mode": "auto", "male": "男歌手", "female": "女歌手", "group": "组合"},
			},
		},
		"notify": Obj{"email_enabled": false, "email_host": "", "email_port": 465, "email_tls": true, "email_user": "", "email_pass": "", "email_from": "", "email_to": "", "wecom_enabled": false, "wecom_webhook": "", "on_download": true, "on_auto": true, "on_error": true, "on_ingest": false},
	}
}

// 类型不符的键会在合并时告警（每个键只报一次），避免"设置项莫名消失"却无日志。
var cfgTypeWarned sync.Map

func warnCfgType(key, want, got string) {
	if _, loaded := cfgTypeWarned.LoadOrStore(key, true); loaded {
		return
	}
	Logf("WARN", "Config key "+key+" has the wrong type (expected "+want+", got "+got+"); kept the original value. Re-save it on the settings page")
}

func kindName(v interface{}) string {
	switch v.(type) {
	case nil:
		return "空"
	case Obj:
		return "对象"
	case []interface{}, []string:
		return "数组"
	case string:
		return "字符串"
	case bool:
		return "布尔"
	case float64, float32, int, int64:
		return "数字"
	}
	return "其他"
}

// MergeObj 把配置补丁叠到旧配置上：嵌套 Obj 递归合并，ReplaceObj 整表替换。
// 配置补丁必须先经过这里再使用；SanitizeConfigPatch 返回的 regions.map/dirs
// 是 ReplaceObj，不是 Obj，直接断言会得到空映射。
func MergeObj(base Obj, over Obj) Obj {
	for k, v := range over {
		if v == nil {
			base[k] = v
			continue
		}
		if rv, ok := v.(ReplaceObj); ok {
			base[k] = Obj(rv)
			continue
		}
		if dv, ok := base[k]; ok {
			_, baseIsObj := dv.(Obj)
			_, overIsObj := v.(Obj)
			if baseIsObj && overIsObj {
				base[k] = MergeObj(dv.(Obj), v.(Obj))
				continue
			}
			if kindName(dv) != kindName(v) {
				warnCfgType(k, kindName(dv), kindName(v))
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

func ValidMusicDir(p string) bool {
	if !validMusicDirSyntax(p) {
		return false
	}
	info, err := os.Stat(filepath.Clean(strings.TrimSpace(p)))
	return err == nil && info.IsDir()
}

// SanitizeConfigPatch 只允许改设置页真正需要的字段。
// 以前 POST /api/config 会把任意 JSON 合并进配置，能改 access_token_hash，
// 也能把 music_dirs 写成 "/"，让后面的路径校验形同虚设。
//
// 返回的补丁里，regions.map/dirs 是 ReplaceObj 而不是 Obj；调用方必须先用
// MergeObj 叠到已保存配置上，再做断言或落盘，否则这两张表会变成空映射。
func SanitizeConfigPatch(body Obj) Obj {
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
	if b, ok := body["artist_alias_seed"].(bool); ok {
		out["artist_alias_seed"] = b
	}
	if raw, ok := body["organize"].(Obj); ok {
		o := Obj{}
		if b, ok := raw["enabled"].(bool); ok {
			o["enabled"] = b
		}
		if b, ok := raw["delete_source"].(bool); ok {
			o["delete_source"] = b
		}
		if b, ok := raw["auto_ingest"].(bool); ok {
			o["auto_ingest"] = b
		}
		if v, ok := raw["auto_ingest_delay"]; ok {
			sec := 0
			switch n := v.(type) {
			case float64:
				sec = int(n)
			case int:
				sec = n
			case int64:
				sec = int(n)
			}
			if sec < 30 {
				sec = 30
			}
			if sec > 3600 {
				sec = 3600
			}
			o["auto_ingest_delay"] = sec
		}
		if b, ok := raw["reuse_album_dir"].(bool); ok {
			o["reuse_album_dir"] = b
		}
		if b, ok := raw["verify_integrity"].(bool); ok {
			o["verify_integrity"] = b
		}
		if v, ok := raw["ffmpeg_path"].(string); ok {
			o["ffmpeg_path"] = strings.TrimSpace(v)
		}
		// 这两条都是路径：只做语法校验，不 stat。NAS 存储池离线时 stat 会失败，
		// 用 stat 过滤会把用户已保存的目录静默清空。
		for _, k := range []string{"inbox", "root"} {
			if v, ok := raw[k].(string); ok {
				p := strings.TrimSpace(v)
				if p == "" {
					o[k] = ""
				} else if validMusicDirSyntax(p) {
					o[k] = filepath.Clean(p)
				}
			}
		}
		if v, ok := raw["template"].(string); ok {
			t := strings.TrimSpace(v)
			// 空模板会让文件直接落到根目录，所以空值一律恢复默认；
			// 含 ".." 的模板可能把文件写出音乐库，直接拒收。
			if t == "" || len([]rune(t)) > 200 || strings.Contains(t, "..") {
				t = ""
			}
			o["template"] = t
		}
		if v, ok := raw["overwrite"].(string); ok {
			switch strings.ToLower(strings.TrimSpace(v)) {
			case "quality", "never", "always":
				o["overwrite"] = strings.ToLower(strings.TrimSpace(v))
			}
		}
		if list, ok := raw["categories"].([]interface{}); ok {
			cats := make([]interface{}, 0, len(list))
			for _, x := range list {
				m, ok := x.(Obj)
				if !ok {
					continue
				}
				dir := strings.TrimSpace(core.Str(m["dir"]))
				// 分类目录名会直接变成路径的一层，含斜杠或超长一律丢弃。
				if dir == "" || len([]rune(dir)) > 40 || strings.ContainsAny(dir, `/\`) {
					continue
				}
				c := Obj{"dir": dir}
				var kws []interface{}
				if k, ok := m["keywords"].([]interface{}); ok {
					for _, s := range k {
						if v := strings.TrimSpace(core.Str(s)); v != "" && len([]rune(v)) <= 40 {
							kws = append(kws, v)
						}
					}
				}
				c["keywords"] = kws
				if b, ok := m["cjk"].(bool); ok {
					c["cjk"] = b
				}
				// script 决定按艺人名字形判地区，只接受四个固定值，
				// 写错了就地丢弃（不猜、不纠正），免得整条规则变成空规则。
				switch strings.ToLower(strings.TrimSpace(core.Str(m["script"]))) {
				case "han", "kana", "hangul", "latin":
					c["script"] = strings.ToLower(strings.TrimSpace(core.Str(m["script"])))
				}
				cats = append(cats, c)
			}
			o["categories"] = cats
		}
		if raw, ok := raw["regions"].(Obj); ok {
			reg := Obj{}
			// 只写这次真的传了的键：以前只要带 regions 就无条件写 enabled/default，
			// 补丁只改 split 时会把已保存的 enabled=false 和默认分类目录悄悄重置。
			if b, has := raw["enabled"].(bool); has {
				reg["enabled"] = b
			}
			// 国家码 → 分类目录。码统一大写成两位字母；
			// 目录名和分类规则同样限制：不含斜杠、不超过 40 字。
			// 整表替换：用户删掉某个国家码后，旧映射不能靠 MergeObj 递归保留。
			if src, ok := raw["map"].(Obj); ok {
				m := Obj{}
				for k, v := range src {
					code := strings.ToUpper(strings.TrimSpace(k))
					dir := strings.TrimSpace(core.Str(v))
					if len([]rune(code)) > 3 || code == "" || strings.ContainsAny(code, `/\`) {
						continue
					}
					if dir == "" || len([]rune(dir)) > 40 || strings.ContainsAny(dir, `/\`) {
						continue
					}
					m[code] = dir
				}
				reg["map"] = ReplaceObj(m)
			}
			// 表是否被用户明确保存过：首屏要展示内置码，用户清空某一行后则必须保持为空。
			if b, has := raw["map_explicit"].(bool); has {
				reg["map_explicit"] = b
			}
			if v, has := raw["default"]; has {
				def := strings.TrimSpace(core.Str(v))
				if len([]rune(def)) > 40 || strings.ContainsAny(def, `/\`) {
					def = ""
				}
				reg["default"] = def
			}
			// 地区类别 → 库里实际目录名（华语→中文 这类固定映射）。
			// 键就是用户在「地区类别表」里写的类别名，不限定四类；
			// 值按目录名规则校验；空值表示这一类不固定，按库里现有目录自动对齐。
			if src, ok := raw["dirs"].(Obj); ok {
				dirs := Obj{}
				for k, v := range src {
					cat := strings.TrimSpace(k)
					if cat == "" || len([]rune(cat)) > 40 || strings.ContainsAny(cat, `/\`) {
						continue
					}
					dir := strings.TrimSpace(core.Str(v))
					if dir == "" {
						continue
					}
					if len([]rune(dir)) > 40 || strings.ContainsAny(dir, `/\`) {
						continue
					}
					dirs[cat] = dir
				}
				// 和 map 一样整表替换：删掉类别行后，目录映射也要跟着消失。
				reg["dirs"] = ReplaceObj(dirs)
			}
			// 手工归类：艺人 → 类别，值按目录名规则校验；空值表示删掉这条覆盖。
			if src, ok := raw["manual"].(Obj); ok {
				manual := Obj{}
				for k, v := range src {
					artist := strings.TrimSpace(k)
					if artist == "" || len([]rune(artist)) > 80 || strings.ContainsAny(artist, `/\`) {
						continue
					}
					cat := strings.TrimSpace(core.Str(v))
					if len([]rune(cat)) > 40 || strings.ContainsAny(cat, `/\`) {
						continue
					}
					if cat == "" {
						continue
					}
					manual[artist] = cat
				}
				reg["manual"] = manual
			}
			// 细分层的三个目录名和分类目录同样限制：不含斜杠、不超过 40 字。
			// 只写用户真的传了的键，没传的沿用已保存值（空串表示该档不单列）。
			// 「忘记」过、不再回补的本地清单艺人（归一化后的名字）。
			if list, ok := raw["skip"].([]interface{}); ok {
				skip := make([]interface{}, 0, len(list))
				for _, x := range list {
					v := strings.TrimSpace(core.Str(x))
					if v == "" || len([]rune(v)) > 80 {
						continue
					}
					skip = append(skip, v)
				}
				reg["skip"] = skip
			}
			if src, ok := raw["split"].(Obj); ok {
				sp := Obj{}
				if m, has := src["mode"].(string); has {
					switch strings.ToLower(strings.TrimSpace(m)) {
					case "auto", "on", "off":
						sp["mode"] = strings.ToLower(strings.TrimSpace(m))
					}
				}
				if b, has := src["enabled"].(bool); has {
					// 老字段保留兼容：关掉等价于 mode=off，打开不强制，交给 auto。
					if !b {
						sp["mode"] = "off"
					} else if _, hasMode := sp["mode"]; !hasMode {
						sp["mode"] = "auto"
					}
				}
				for _, k := range []string{"male", "female", "group"} {
					if v, has := src[k].(string); has {
						v = strings.TrimSpace(v)
						if len([]rune(v)) > 40 || strings.ContainsAny(v, `/\`) {
							v = ""
						}
						sp[k] = v
					}
				}
				reg["split"] = sp
			}
			o["regions"] = reg
		}
		out["organize"] = o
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
	for _, k := range []string{"rename_audio_with_lrc", "skip_hidden", "write_instrumental_lrc", "tag_write", "verify_skip_instrumental"} {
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
		for _, k := range []string{"email_enabled", "email_tls", "wecom_enabled", "on_download", "on_auto", "on_error", "on_ingest"} {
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
	_, err := UpdateConfigWithWarnings(mutate)
	return err
}

// UpdateConfigWithWarnings 与 UpdateConfig 相同，但把「新增音乐目录当前不可写」
// 这类不致命问题返回给调用方，让保存接口能把目录和授权位置直接提示给用户，
// 而不是只写一条 WARN 日志。
func UpdateConfigWithWarnings(mutate func(cfg Obj) error) ([]string, error) {
	cfgMu.Lock()
	cfg := LoadConfig()
	if err := mutate(cfg); err != nil {
		cfgMu.Unlock()
		return nil, err
	}
	newDirs, err := saveConfigLocked(cfg)
	cfgMu.Unlock()
	if err != nil {
		return nil, err
	}
	// 文件检查放在锁外等待：网络盘 Stat/CreateTemp 可能很慢，
	// 不能让一次保存把其他配置写入（Cookie、密码等）一起堵住。
	return waitDirCheck(newDirs), nil
}

func LoadConfig() Obj {
	if cfg, ok := cachedConfig(); ok {
		return cfg
	}
	// 读盘到写缓存之间可能被并发保存抢先：SaveConfig 会作废缓存并换掉文件。
	// 若此时把「旧内容」配上「新签名」写进缓存，之后会一直命中旧配置（旧口令、
	// 旧目录都可能继续生效），直到重启。这里先记签名、读完再核对，变了就重读。
	for attempt := 0; attempt < 3; attempt++ {
		sig := configFileSig()
		cfg := readConfigFromDisk()
		if configFileSig() != sig {
			continue
		}
		storeConfigCacheAt(cfg, sig)
		return cloneCfg(cfg)
	}
	cfg := readConfigFromDisk()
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

// storeConfigCacheAt 只在「读到的内容」与「读前记下的签名」仍一致时调用，
// 避免把过期内容冠上新签名。
func storeConfigCacheAt(cfg Obj, sig string) {
	cfgCacheMu.Lock()
	cfgCache = &configCacheEntry{path: configFile, sig: sig, cfg: cfg}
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

// markRegionTablesForReplace 把磁盘配置里的地区映射表标记为整表替换。
// 只在读取默认配置与磁盘配置合并时使用：默认 map 有完整内置码，
// 逐键合并会把用户已经删掉的码补回来。
func markRegionTablesForReplace(stored Obj) {
	org, ok := stored["organize"].(Obj)
	if !ok {
		return
	}
	reg, ok := org["regions"].(Obj)
	if !ok {
		return
	}
	for _, k := range []string{"map", "dirs"} {
		if v, ok := reg[k].(Obj); ok {
			reg[k] = ReplaceObj(v)
		}
	}
}

func readConfigFromDisk() Obj {
	cfg := defaultConfig()
	b, err := os.ReadFile(configFile) // #nosec G304 -- configFile 是固定私有数据目录下的配置文件
	if err == nil {
		var stored Obj
		if json.Unmarshal(b, &stored) == nil {
			// 默认配置里有一整套内置国家码。stored 里已经有 map/dirs 时，
			// 这两张表必须以磁盘上的为准，否则用户删掉的码会在每次启动/读配置时
			// 被默认值补回来，保存时的整表替换也等于没生效。
			markRegionTablesForReplace(stored)
			cfg = MergeObj(cfg, stored)
			// 2.3.02 起备份体系下线：老版本 config.json 里的 auto_backup / backup_mode
			// 直接丢弃，不再随保存写回，也不让前端看到已经不存在的开关。
			delete(cfg, "auto_backup")
			delete(cfg, "backup_mode")
			// 进程启动后的第一次成功读取留一份有效快照，供配置损坏时恢复。
			// 不能每次 LoadConfig 都写：登录失败计数等路径会频繁读配置。
			if len(b) > 0 && configSnapshotted.CompareAndSwap(false, true) {
				if snapErr := AtomicWriteMode(configFile+".lastgood", string(b), 0o600); snapErr != nil {
					Logf("WARN", "Failed to write the valid config snapshot: "+snapErr.Error())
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
				Logf("WARN", "Config file corrupted and backup failed: "+renameErr.Error())
			} else {
				configCorruptBackup.Store(backup)
				Logf("WARN", "Config file corrupted; backed up to "+backup+"; using defaults this time")
			}
		}
	} else if !os.IsNotExist(err) {
		Logf("WARN", "Failed to read the config file: "+err.Error())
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
				return "", core.NewAppError("config_backup_missing", "没有可用的配置备份", nil)
			}
			src = corrupt
		}
	case "corrupt":
		src = corrupt
		if src == "" {
			return "", core.NewAppError("config_corrupt_backup_missing", "没有配置损坏备份", nil)
		}
	default:
		return "", core.NewAppError("config_restore_source_unknown", "未知的恢复来源："+source, core.Obj{"source": source})
	}

	b, err := os.ReadFile(src) // #nosec G304 -- src 只可能是 config.json.lastgood 或受控的 .corrupt 路径
	if err != nil {
		return "", core.NewAppError("config_restore_read_failed", "读取恢复源失败："+err.Error(), core.Obj{"detail": err.Error()})
	}
	var parsed Obj
	if err := json.Unmarshal(b, &parsed); err != nil {
		return "", core.NewAppError("config_restore_invalid_json", "恢复源不是有效 JSON（"+filepath.Base(src)+"），请先手工修复后再恢复", core.Obj{"file": filepath.Base(src)})
	}
	if len(parsed) == 0 {
		return "", core.NewAppError("config_restore_empty", "恢复源是空配置，已拒绝覆盖", nil)
	}
	if err := AtomicWriteMode(configFile, string(b), 0o600); err != nil {
		return "", core.NewAppError("config_restore_write_failed", "写回配置失败："+err.Error(), core.Obj{"detail": err.Error()})
	}
	configCorrupt.Store(false)
	configCorruptBackup.Store("")
	configSnapshotted.Store(true)
	Logf("INFO", "Config restored from backup: "+src)
	return src, nil
}

func AtomicWrite(path, data string) error {
	return AtomicWriteMode(path, data, 0o644)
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
func AtomicWriteMode(path, data string, mode os.FileMode) error {
	muFS.Lock()
	defer muFS.Unlock()
	tmp := fmt.Sprintf("%s.%d.tmp", path, time.Now().UnixNano())
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, mode) // #nosec G304 -- tmp 由 path 同目录固定后缀生成
	if err != nil {
		return WrapDirWriteError(err, path)
	}
	if _, err := f.WriteString(data); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return WrapDirWriteError(err, path)
	}
	// chmod 在 exFAT/NTFS/SMB/CIFS 上可能返回 EPERM/EOPNOTSUPP；权限没设上
	// 不应该让整个保存失败（旧代码失败即删临时文件，配置/歌词会写不进去）。
	_ = f.Chmod(mode)
	// rename 前必须真的把内容刷到磁盘：Sync 失败（EIO/ENOSPC）还继续改名，
	// 掉电后可能只剩空文件或半截配置，原文件也已被顶掉。失败就删临时文件保留原文件。
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return WrapDirWriteError(err, path)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return WrapDirWriteError(err, path)
	}
	// 应用账号（或 root）在用户曲库新建的 .lrc 不能改变原文件属主；保留原文件
	// 所有者，新建文件则继承父目录所有者（无法获取时静默跳过）。
	PreserveOwner(tmp, path)
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return WrapDirWriteError(err, path)
	}
	syncDirBestEffort(filepath.Dir(path))
	return nil
}

func SaveConfig(cfg Obj) error {
	cfgMu.Lock()
	newDirs, err := saveConfigLocked(cfg)
	cfgMu.Unlock()
	if err != nil {
		return err
	}
	// 启动/迁移等路径不需要立刻拿到检查结果：入队后立即返回，
	// 由唯一的后台 worker 顺序执行，避免每次保存都新起 goroutine。
	enqueueDirCheck(newDirs, true)
	return nil
}

// saveConfigLocked 要求调用方已持有 cfgMu。只负责落盘与缓存失效，
// 不在这里等目录检查结果。
func saveConfigLocked(cfg Obj) ([]string, error) {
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
		return nil, core.NewDetailError("config_marshal_failed", err, core.Obj{"detail": err.Error()})
	}
	// 数据目录被外部清理/迁移后，保存配置不应因为父目录消失而失败；
	// 这里补一次 MkdirAll，权限沿用数据目录的 0750。
	if err := os.MkdirAll(filepath.Dir(configFile), 0o750); err != nil {
		// 裸错误只会显示 "mkdir /vol2/...: permission denied"，用户不知道该给
		// 哪个目录授权；这里统一包装成可执行的提示。
		werr := WrapDirWriteErrorDir(err, filepath.Dir(configFile))
		return nil, core.NewDetailError("config_dir_create_failed", werr, core.Obj{"detail": werr.Error()})
	}
	// 目录写权限不再在保存配置时遍历全库探测（大库会把磁盘挨个叫醒）。
	// 只对本次新增（含改动后变成的新路径）的目录做一次单点写检查。
	prevCfg := cachedConfigOrLoad()
	if err := AtomicWriteMode(configFile, string(b), 0o600); err != nil {
		return nil, core.NewDetailError("config_write_failed", err, core.Obj{"detail": err.Error()})
	}
	// 写成功就把缓存作废，下一次 LoadConfig 直接读到新内容。
	resetConfigCache()
	// music_dirs 真的变了就把上一次目录体检标记 stale：同进程内刚改完配置
	// 继续显示旧目录列表的体检结果会误导用户。只对目录变化触发，其他字段
	// （比如 cover_cache_max_mb / smtp）不影响体检有效性。
	// music_dirs 或 exclude_dirs 真的变了就把上一次目录体检标记 stale：
	// 体检同时受两者影响，只看 music_dirs 会让排除目录的改动继续显示旧结果。
	if !SameDirProbeInputs(prevCfg, cfg) {
		MarkDirProbeStale()
	}
	return NewMusicDirs(prevCfg, cfg), nil
}

// ---------------- 新增目录写权限检查（单 worker + 有界等待） ----------------

const (
	// 超时后迟到结果最多攒这么多条，防止极端情况下无限增长。
	dirCheckPendingMax = 50
	// worker 被卡死时，排队批次的上限；超过后新保存不再堆积，直接提示未检查。
	dirCheckQueueMax = 64
)

// 检查参数做成变量，便于测试用短超时验证超时/看门狗行为。
var (
	// 保存请求等待检查结果的上限。
	dirCheckWait = 2 * time.Second
	// 单批检查超过这个时长仍未返回，判定 worker 被存储卡死。
	dirCheckStuckAfter = 30 * time.Second
	// 同时允许多少个「已放弃但仍阻塞」的 worker。每个只泄漏一个 goroutine；
	// 达到上限后新保存直接提示不可用，已返回的 worker 会让配额自动恢复。
	dirCheckMaxStuck = 3
	// 检查函数本身，测试可替换。
	dirCheckFn = checkNewMusicDirs
)

type dirCheckBatch struct {
	dirs   []string
	silent bool // 不关心结果（SaveConfig 启动路径），只保留 WARN 日志

	// ready 关闭表示 result 已就绪。不能用「非阻塞 send」通知等待方：
	// 发送方可能抢在接收方 park 之前执行，结果会被误判成超时丢掉。
	mu     sync.Mutex
	result []string
	done   bool
	late   bool // 等待方已超时离开，结果转为 pending 提示
	ready  chan struct{}
}

var (
	dirCheckMu         sync.Mutex
	dirCheckQueue      []*dirCheckBatch
	dirCheckRunning    bool
	dirCheckGen        int // 当前有效 worker 代次；卡死后 +1 让旧 worker 退出
	dirCheckInFlight   *dirCheckBatch
	dirCheckInFlightAt time.Time
	dirCheckAbandoned  int // 已被放弃、goroutine 仍阻塞在 syscall 里的 worker 数
	dirCheckPending    []string
)

func appendDirCheckPendingLocked(msgs []string) {
	room := dirCheckPendingMax - len(dirCheckPending)
	if room <= 0 {
		return
	}
	if len(msgs) > room {
		msgs = msgs[:room]
	}
	dirCheckPending = append(dirCheckPending, msgs...)
}

// failDirCheckQueueLocked 把排队批次标记为「未能执行」：仍在等待的保存请求
// 立即拿到明确原因，不用白等 2 秒超时；已经超时离开的批次转入 pending。
// 调用方需持有 dirCheckMu。
func failDirCheckQueueLocked() {
	const msg = "目录权限检查未能执行：存储长时间无响应，请检查网络盘/存储池后重试"
	for _, b := range dirCheckQueue {
		if b.silent {
			continue
		}
		b.mu.Lock()
		if b.late {
			b.done = true
			b.mu.Unlock()
			appendDirCheckPendingLocked([]string{msg})
			continue
		}
		b.result = []string{msg}
		b.done = true
		b.mu.Unlock()
		close(b.ready)
	}
}

// enqueueDirCheck 追加一批目录检查。正常情况下全局只有一个 worker；
// 若它被存储卡死，看门狗会放弃这一代并交给新 worker，最多放弃 dirCheckMaxStuck 个。
func enqueueDirCheck(dirs []string, silent bool) *dirCheckBatch {
	if len(dirs) == 0 {
		return nil
	}
	dirCheckMu.Lock()
	if len(dirCheckQueue) >= dirCheckQueueMax || dirCheckAbandoned >= dirCheckMaxStuck {
		dirCheckMu.Unlock()
		return nil
	}
	b := &dirCheckBatch{dirs: dirs, silent: silent, ready: make(chan struct{})}
	dirCheckQueue = append(dirCheckQueue, b)
	start := !dirCheckRunning
	if start {
		dirCheckRunning = true
		dirCheckGen++
	}
	gen := dirCheckGen
	dirCheckMu.Unlock()
	if start {
		go dirCheckLoop(gen)
		go dirCheckWatchdog(gen)
	}
	return b
}

func dirCheckLoop(gen int) {
	for {
		dirCheckMu.Lock()
		if dirCheckGen != gen {
			// 已被看门狗放弃：不再消费队列（避免和新 worker 重复执行）。
			dirCheckMu.Unlock()
			return
		}
		if len(dirCheckQueue) == 0 {
			dirCheckRunning = false
			dirCheckInFlight = nil
			dirCheckMu.Unlock()
			return
		}
		b := dirCheckQueue[0]
		dirCheckQueue = dirCheckQueue[1:]
		dirCheckInFlight = b
		dirCheckInFlightAt = time.Now()
		fn := dirCheckFn // 在锁内取快照，避免与测试替换钩子并发读写
		dirCheckMu.Unlock()

		warns := fn(b.dirs)

		dirCheckMu.Lock()
		if dirCheckGen == gen {
			dirCheckInFlight = nil
		} else if dirCheckAbandoned > 0 {
			// 被放弃的 worker 终于返回：归还一个并发配额（存储重新响应）。
			dirCheckAbandoned--
		}
		dirCheckMu.Unlock()

		if b.silent {
			continue
		}
		// 结果先落到批次里再关 ready，等待方无论何时被唤醒都能读到。
		b.mu.Lock()
		b.result = warns
		toPending := b.late
		b.done = true
		b.mu.Unlock()
		close(b.ready)
		if toPending {
			// 调用方已经超时离开：结果先存着，设置页下次拉取体检结果时展示。
			dirCheckMu.Lock()
			appendDirCheckPendingLocked(warns)
			dirCheckMu.Unlock()
		}
	}
}

// dirCheckWatchdog 监视某一代 worker；单批超过 dirCheckStuckAfter 就判定卡死，
// 放弃该代并把队列交给新 worker。被放弃的 goroutine 无法强制取消（阻塞的
// syscall 只有进程退出才能解除），但数量被 dirCheckMaxStuck 严格限制。
func dirCheckWatchdog(gen int) {
	dirCheckMu.Lock()
	stuckAfter := dirCheckStuckAfter
	dirCheckMu.Unlock()
	tick := stuckAfter / 3
	if tick < 5*time.Millisecond {
		tick = 5 * time.Millisecond
	}
	ticker := time.NewTicker(tick)
	defer ticker.Stop()
	for range ticker.C {
		dirCheckMu.Lock()
		if dirCheckGen != gen || !dirCheckRunning {
			dirCheckMu.Unlock()
			return
		}
		if dirCheckInFlight == nil || time.Since(dirCheckInFlightAt) < stuckAfter {
			dirCheckMu.Unlock()
			continue
		}
		// 当前这一代卡死：作废它。
		dirCheckAbandoned++
		dirCheckInFlight = nil
		if dirCheckAbandoned >= dirCheckMaxStuck || len(dirCheckQueue) == 0 {
			// 不再重启（可能存储已离线）：排队批次立刻写回明确原因，
			// 不让保存请求白等 2 秒超时；已超时离开的转 pending。
			failDirCheckQueueLocked()
			dirCheckQueue = nil
			dirCheckRunning = false
			dirCheckGen++
			dirCheckMu.Unlock()
			return
		}
		// 还有配额：换一代 worker 继续处理队列。
		dirCheckGen++
		newGen := dirCheckGen
		dirCheckMu.Unlock()
		go dirCheckLoop(newGen)
		go dirCheckWatchdog(newGen)
		return
	}
}

// waitDirCheck 等待本次检查最多 2 秒。超时不取消检查（阻塞的 syscall 无法取消），
// 迟到结果会转成 pending 提示；存储彻底卡死时由看门狗兜底并返回明确提示。
func waitDirCheck(dirs []string) []string {
	if len(dirs) == 0 {
		return nil
	}
	b := enqueueDirCheck(dirs, false)
	if b == nil {
		return []string{"目录权限检查暂不可用（存储可能长时间无响应或排队过多），配置已保存；请检查存储后在设置页手动全库体检"}
	}
	dirCheckMu.Lock()
	wait := dirCheckWait
	dirCheckMu.Unlock()
	select {
	case <-b.ready:
		b.mu.Lock()
		out := b.result
		b.mu.Unlock()
		return out
	case <-time.After(wait):
		b.mu.Lock()
		if b.done {
			// 结果其实已经就绪，只是刚好撞上超时分支：直接取走。
			out := b.result
			b.mu.Unlock()
			return out
		}
		b.late = true
		b.mu.Unlock()
		return []string{"新增目录权限检查超时（目录可能在休眠的网络盘上），配置已保存；检查结果稍后显示在设置页「目录权限体检」区"}
	}
}

// TakePendingDirWarnings 返回并清空超时批次后来才完成的失败提示，
// 由 /api/dirprobe 随体检结果一起带给前端。
func TakePendingDirWarnings() []string {
	dirCheckMu.Lock()
	defer dirCheckMu.Unlock()
	out := dirCheckPending
	dirCheckPending = nil
	return out
}

// cachedConfigOrLoad 取当前配置（优先缓存，未命中落盘读一次）；仅用于
// 保存配置前后的新增目录对比，保存是低频操作，多一次读取可忽略。
func cachedConfigOrLoad() Obj {
	if cfg, ok := cachedConfig(); ok {
		return cfg
	}
	return LoadConfig()
}

// checkNewMusicDirs 只检查本次新增的音乐目录能否写入，不遍历子目录。
// 返回每条失败提示，供保存接口原样展示给用户。
func checkNewMusicDirs(dirs []string) []string {
	var warns []string
	for _, d := range dirs {
		if err := CheckDirAccess(d, true); err != nil {
			msg := "新增音乐目录权限检查未通过：" + DescribeFSAccessError(err, d, true)
			Logf("WARN", msg)
			warns = append(warns, msg)
		}
	}
	return warns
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
	// DbTracks(...).(Obj) 会静默跳过，曲目在界面上等于“消失”，直到下次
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
	db, err := activeRepo().Load()
	if err == nil {
		fillLrcName(db)
		return db
	}
	// 只有「首次启动、库文件不存在」才允许按空库启动。
	if errors.Is(err, ErrRepoNotExist) {
		return Obj{"updated": 0, "tracks": Obj{}}
	}
	// 其余情况都说明磁盘上的曲库此刻不可信：权限错误、NAS 瞬时 I/O 失败、
	// 文件被锁，或文件读到了但解析失败/结构异常。一律进入写保护，避免
	// 内存空库在后续扫描/保存时把原文件覆盖掉。
	dbCorrupt.Store(true)
	if errors.Is(err, ErrRepoCorrupt) {
		// 解析失败或结构异常：改名留档，避免后续写操作覆盖原始内容。
		repo := activeRepo()
		if corrupt, renErr := repo.BackupCorrupt(); renErr == nil {
			Logf("ERROR", "Library file corrupted or structurally invalid; backed up as "+filepath.Base(corrupt)+"; automatic library writes paused. Run a full scan to recover")
		} else {
			Logf("ERROR", "Library file corrupted or structurally invalid and cannot be renamed for retention: "+renErr.Error()+"; automatic library writes paused. Run a full scan to recover")
		}
	} else {
		// 源文件还在，不要改名；等权限/存储池恢复后重新完整扫描即可解除保护。
		Logf("ERROR", "Failed to read the library file; automatic writes paused: "+err.Error()+"; check data-directory permissions or storage-pool status, then run a full scan")
	}
	return Obj{"updated": 0, "tracks": Obj{}}
}

// fillLrcName 老库可能没有 lrc_name（2.0.2 早期 inspect 漏写），读入时补上，
// 免得界面/报表空着。两种存储实现共用，避免迁移前后行为不一致。
func fillLrcName(db Obj) {
	tm, ok := db["tracks"].(Obj)
	if !ok {
		return
	}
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

// saveDBUnlocked 落盘。prev 是写前的曲库快照，SQLite 实现据此只写变化的行；
// 传 nil 表示全库替换（完整扫描）。
func saveDBUnlocked(prev, db Obj) error {
	db["rev"] = time.Now().UnixMilli()
	db["updated"] = time.Now().Unix()
	return activeRepo().Save(prev, db)
}

// saveDB 落盘。调用方不能已持有 dbMu，否则会死锁。
func DbTracks(db Obj) Obj {
	if t, ok := db["tracks"].(Obj); ok {
		return t
	}
	return Obj{}
}

func CfgBool(cfg Obj, key string) bool {
	v, _ := cfg[key].(bool)
	return v
}

func CfgStr(cfg Obj, key string) string { return core.CfgStr(cfg, key) }

func CfgInt(cfg Obj, key string) int { return core.CfgInt(cfg, key) }

func MusicDirs(cfg Obj) []string {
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
	case string:
		// 老版本/手改配置可能把目录写成单个字符串，兼容一下免得目录"消失"。
		if strings.TrimSpace(v) != "" {
			out = []string{v}
			warnCfgType("music_dirs", "数组", "字符串")
		}
	}
	return out
}

func ExcludeDirs(cfg Obj) map[string]bool {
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

func AuthOf(cfg Obj) (string, bool) {
	user := CfgStr(cfg, "username")
	if user == "" {
		user = "admin"
	}
	has := CfgStr(cfg, "access_token_hash") != "" || CfgStr(cfg, "access_token") != ""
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
func PasswordHashNeedsUpgrade(cfg Obj) bool {
	h := CfgStr(cfg, "access_token_hash")
	if h == "" {
		return CfgStr(cfg, "access_token") != ""
	}
	return !strings.HasPrefix(h, "pbkdf2-hmac-sha256$")
}

// passwordOK 校验口令；老明文配置也能通过。
func PasswordOK(cfg Obj, pw string) bool {
	if h := CfgStr(cfg, "access_token_hash"); h != "" {
		return verifyPassword(h, pw)
	}
	return verifyPassword(CfgStr(cfg, "access_token"), pw)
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

func SetupCodePath() string { return filepath.Join(dataDir, "setup-code.txt") }

func RemoveSetupCodeFile() { _ = os.Remove(SetupCodePath()) }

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
func EnsureSetupCode() {
	cfg := LoadConfig()
	if _, has := AuthOf(cfg); has {
		RemoveSetupCodeFile()
		return
	}
	if b, err := os.ReadFile(SetupCodePath()); err == nil && strings.TrimSpace(string(b)) != "" {
		return
	}
	_ = AtomicWriteMode(SetupCodePath(), randomSetupCode()+"\n", 0o600)
}

// ---------------- 默认管理员与一次性初始密码 ----------------
// 首次启动不再让用户在网页上自设密码，而是直接生成内置账号 admin 的随机
// 初始密码，显示在首次登录页；登录后必须改密才能使用。初始密码同时落盘
// 到 0600 的 initial-password.txt，供局域网直连或网关入口读取。

const initialPasswordLen = 12

func InitialPasswordPath() string { return filepath.Join(dataDir, "initial-password.txt") }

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

func MustChangePassword(cfg Obj) bool {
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
func EnsureInitialAuth() (string, bool) {
	// config.json 已损坏时绝不能凭空重建管理员：readConfigFromDisk 刚把坏文件
	// 备份并置了 config_corrupt，这里再 SetPassword+SaveConfig 等于把“损坏保护”
	// 变成静默重置，用户会以为所有设置被清空却又能用新初始密码登录。
	if ConfigCorrupt() {
		return "", false
	}
	cfg := LoadConfig()
	if _, has := AuthOf(cfg); has {
		if MustChangePassword(cfg) {
			if pw := InitialPassword(); pw != "" {
				return pw, false
			}
			// 标记还在但文件丢了（升级或误删）：重新生成一个，避免用户被锁死。
			pw := randomInitialPassword()
			cfg["username"] = "admin"
			cfg["must_change_password"] = true
			SetPassword(cfg, pw)
			if err := SaveConfig(cfg); err != nil {
				Logf("WARN", "Failed to generate the initial password: "+err.Error())
				return "", false
			}
			_ = AtomicWriteMode(InitialPasswordPath(), pw+"\n", 0o600)
			return pw, true
		}
		RemoveInitialPasswordFile()
		return "", false
	}
	pw := randomInitialPassword()
	cfg["username"] = "admin"
	cfg["must_change_password"] = true
	SetPassword(cfg, pw)
	ClearSetupCode(cfg)
	if err := SaveConfig(cfg); err != nil {
		Logf("WARN", "Failed to create the default administrator: "+err.Error())
		return "", false
	}
	if err := AtomicWriteMode(InitialPasswordPath(), pw+"\n", 0o600); err != nil {
		Logf("WARN", "Failed to write the initial password file: "+err.Error())
	}
	RemoveSetupCodeFile()
	return pw, true
}

func InitialPassword() string {
	b, err := os.ReadFile(InitialPasswordPath())
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func RemoveInitialPasswordFile() { _ = os.Remove(InitialPasswordPath()) }

func readSetupCode() string {
	b, err := os.ReadFile(SetupCodePath())
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// setupCodeOK 常量时间比较首设设置码。文件不存在或内容为空时一律返回 false，
// 保证「没有设置码」不会被空串绕过。
func SetupCodeOK(code string) bool {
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

func ClearSetupCode(cfg Obj) {
	delete(cfg, "setup_code_hash")
	RemoveSetupCodeFile()
}

// upgradePassword 把明文/新口令统一写成哈希。
func SetPassword(cfg Obj, pw string) {
	cfg["access_token_hash"] = hashPassword(pw)
	delete(cfg, "access_token")
}
