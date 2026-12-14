package store

// 配置校验：音乐目录语法/可达性、前端补丁白名单化。
import (
	"net"
	"os"
	"path/filepath"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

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
