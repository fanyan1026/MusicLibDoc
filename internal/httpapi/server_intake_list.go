package httpapi

// 最近入库的查询解析与条目组装。

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"os"
	"path"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/fanyan1026/MusicLibDoc/internal/app"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/intake"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// intakeListQuery 是最近入库的查询条件。
type intakeListQuery struct {
	limit, offset  int
	scope          string
	source, status string
}

// parseIntakeQuery 解析 limit/offset/scope 与老接口的过滤条件。
func parseIntakeQuery(r *http.Request) intakeListQuery {
	q := intakeListQuery{limit: 50}
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		// Query 里是字符串，core.NumOr 不解析字符串；0 必须被当成 0（不截断），
		// 不能再回落到默认 50。
		if n, cerr := strconv.Atoi(raw); cerr == nil {
			q.limit = n
		}
		if q.limit < 0 {
			q.limit = 50
		}
		if q.limit > 1200 {
			q.limit = 1200
		}
	}
	if raw := strings.TrimSpace(r.URL.Query().Get("offset")); raw != "" {
		if n, cerr := strconv.Atoi(raw); cerr == nil && n > 0 {
			q.offset = n
		}
	}
	q.scope = r.URL.Query().Get("scope")
	q.source = r.URL.Query().Get("source")
	q.status = r.URL.Query().Get("status")
	return q
}

// intakeSelect 按 scope 取全集、算每张专辑的条数，再切页。
func intakeSelect(led *intake.Ledger, q intakeListQuery) ([]intake.Entry, int, map[string]int, bool) {
	var all []intake.Entry
	switch q.scope {
	case "queue", "pending":
		// 前端把待确认视图叫 pending，旧调用叫 queue：两者都是「已入账、未人工确认」的队列。
		all = led.Queue(0)
	case "confirmed":
		all = led.Confirmed(0)
	default:
		// 不带 scope 的老接口也按完整集合算 total；limit 只控制返回条数。
		all = led.List(0, q.source, q.status)
	}
	counts := map[string]int{}
	for _, e := range all {
		counts[intakeAlbumKey(e.Dst)]++
	}
	entries, hasMore := intakePage(all, q.offset, q.limit)
	return entries, len(all), counts, hasMore
}

// intakeTracksByPath 读一份「入库路径 → 曲目」索引，供附状态用。
func intakeTracksByPath() map[string]map[string]any {
	tracks := map[string]map[string]any{}
	store.DbRead(func(lib *model.Library) {
		for _, t := range lib.Tracks {
			if p := t.Path; p != "" {
				tracks[p] = t.Obj()
			}
		}
	})
	return tracks
}

// intakeItem 把一条账本记录转成前端条目，命中曲库时再补曲目状态。
func intakeItem(r *http.Request, e intake.Entry, albumCounts map[string]int, tracks map[string]map[string]any) map[string]any {
	// 备注文本与结构化参数里可能嵌着 src/dst 绝对路径：连同顶层路径字段一起，
	// 对只读访客脱敏，避免访客从备注反推出音乐库/待整理目录的绝对路径。
	hints := append([]string{e.Src, e.Dst}, e.Sidecars...)
	o := map[string]any{
		"id": e.ID, "at": e.At, "source": e.Source,
		"src": viewerPath(r, e.Src), "dst": viewerPath(r, e.Dst), "size": e.Size,
		// path 是前端「改标签 / 改路径」用的当前文件路径。接口早期只给 dst，
		// 工作台按 path 禁用按钮，导致最近入库的「改标签」永远点不动。
		"path":   viewerPath(r, e.Dst),
		"status": e.Status, "note": maskViewerNoteText(r, e.Note, hints...), "review": e.Review,
		"job_id": e.JobID,
	}
	if len(e.NoteParts) > 0 {
		o["note_parts"] = maskViewerNoteParts(r, e.NoteParts, hints...)
	}
	key := intakeAlbumKey(e.Dst)
	// album_key 用来把同一专辑目录的条目归到一起。管理员仍拿完整路径兼容旧前端；
	// 只读访客只能拿到按目录派生的稳定哈希，避免从最近入库列表推出音乐库绝对路径。
	o["album_key"] = viewerAlbumKey(r, key)
	if n := albumCounts[key]; n > 0 {
		o["album_count"] = n
	}
	if len(e.Sidecars) > 0 {
		// 只报文件名：完整路径对用户没意义，还占屏幕。
		names := make([]interface{}, 0, len(e.Sidecars))
		for _, sc := range e.Sidecars {
			names = append(names, pathBaseName(sc))
		}
		o["sidecars"] = names
	}
	if t, ok := tracks[e.Dst]; ok {
		// 库里记录还在但文件已经被撤走/手删：索引是旧的，不能报成“已入库”。
		if _, err := os.Stat(e.Dst); err == nil {
			intakeLibFields(r, o, t)
		} else {
			o["file_missing"] = true
		}
	}
	return o
}

// viewerAlbumKey 返回最近入库响应里的专辑归并键：管理员保留完整目录路径，
// 访客只拿不可逆哈希，同一目录的条目仍归到同一组，不同目录即使同名也不碰撞。
func viewerAlbumKey(r *http.Request, key string) string {
	if !GatewayViewer(r) {
		return key
	}
	sum := sha256.Sum256([]byte(key))
	return "album-" + hex.EncodeToString(sum[:8])
}

// viewerPathParamKeys 是备注结构化参数里承载文件/目录路径的键。
var viewerPathParamKeys = map[string]bool{
	"path": true, "src": true, "dst": true, "backup": true, "dir": true,
}

// 备注自由文本里可能出现的绝对路径形态：Windows 盘符（C:\... 或 C:/...）、
// UNC（\\server\share\...）、Unix 绝对路径（/home/...）。hints 只覆盖已落位的
// src/dst/sidecars，sidecar 失败的新目标路径不在 hints 内，必须靠正则兜底。
//
// 路径段允许内含空格（`/vol1/My Music/x.lrc`）：空格只出现在段内、且后面必须还有
// 非空格字符，避免把「/vol1/x 失败」里的普通文字一起吃进路径。
const notePathSeg = `[^\s\\/]+(?:[ \t][^\s\\/]+)*`

var (
	// noteURLRe 先摘掉 URL：放宽后的绝对路径正则会把 https://host/a/b 的路径部分当成本地
	// 路径，替换成 `b` 会破坏日志原文。
	noteURLRe    = regexp.MustCompile(`(?i)\b(?:https?|ftp)://[^\s]+`)
	winAbsPathRe = regexp.MustCompile(`(?i)\b[A-Za-z]:[\\/]` + notePathSeg + `(?:[\\/]` + notePathSeg + `)*|\\\\[^\s\\/]+\\[^\s\\/]+(?:\\` + notePathSeg + `)*`)
	// unixAbsPathRe 额外要求两点，避免把普通数字串当路径改写：
	//  1) 前面是开头、标点，或中日韩字符（`320/44100`、`a/b` 这类数字/拉丁字母串不能命中；
	//     但中文紧贴路径如「见/vol1/x」必须能命中，否则整段路径原样泄漏）；
	//  2) 至少两段（`/44100` 这种单段不像绝对路径，漏脱敏也只丢一个斜杠）。
	// 前导字符用捕获组带回来，替换时原样拼回。
	unixAbsPathRe = regexp.MustCompile(`(^|[^\p{L}\p{N}_/]|[\p{Han}\p{Hiragana}\p{Katakana}\p{Hangul}])((?:/` + notePathSeg + `){2,})`)
)

// pathBaseName 取跨平台路径的文件名：先统一成 `/` 再取 Base。
//
// 生产环境（Linux NAS）的 filepath.Base 不把 `\` 当分隔符，Windows 路径
// `C:\Music\x.lrc` 会被原样返回，脱敏等于没做；这里统一按 POSIX 语义取。
func pathBaseName(p string) string {
	p = strings.ReplaceAll(p, `\`, `/`)
	if p == "" || p == "/" {
		return p
	}
	p = strings.TrimRight(p, "/")
	if p == "" {
		return "/"
	}
	return path.Base(p)
}

// maskPathBase 把一段匹配到的绝对路径收成文件名；尾部目录分隔符先去掉再取 Base。
func maskPathBase(p string) string {
	return pathBaseName(p)
}

// maskViewerNoteText 把备注自由文本里出现的绝对路径替换成文件名；仅对只读访客，
// 管理员/本机登录原样保留便于诊断。hints 内已知路径优先替换，再按任意绝对路径形态兜底。
func maskViewerNoteText(r *http.Request, text string, hints ...string) string {
	if text == "" || !GatewayViewer(r) {
		return text
	}
	// 先用占位符摘掉 URL 再脱敏，最后还原：否则 `https://host/a/b` 会被当成绝对路径
	// 收成 `b`，备注原文就被破坏了。
	var urls []string
	text = noteURLRe.ReplaceAllStringFunc(text, func(u string) string {
		urls = append(urls, u)
		return "\x00u" + strconv.Itoa(len(urls)-1) + "\x00"
	})
	for _, h := range hints {
		if h == "" || !strings.Contains(text, h) {
			continue
		}
		text = strings.ReplaceAll(text, h, pathBaseName(h))
	}
	text = winAbsPathRe.ReplaceAllStringFunc(text, maskPathBase)
	text = unixAbsPathRe.ReplaceAllStringFunc(text, func(m string) string {
		// 第一个 rune 是前导分隔符（非字母数字），原样保留，只脱敏其后的路径。
		r, size := utf8.DecodeRuneInString(m)
		if r == '/' {
			return maskPathBase(m)
		}
		return m[:size] + maskPathBase(m[size:])
	})
	for i, u := range urls {
		text = strings.ReplaceAll(text, "\x00u"+strconv.Itoa(i)+"\x00", u)
	}
	return text
}

// maskViewerParamValue 递归脱敏结构化备注参数：路径键只留文件名，其余字符串走文本正则，
// 嵌套对象/数组继续向下展开；仅对只读访客。
func maskViewerParamValue(r *http.Request, key string, v interface{}, hints ...string) interface{} {
	switch t := v.(type) {
	case string:
		if viewerPathParamKeys[key] {
			return viewerPath(r, t)
		}
		return maskViewerNoteText(r, t, hints...)
	case map[string]any:
		return maskViewerNoteParams(r, t, hints...)
	case []interface{}:
		out := make([]interface{}, len(t))
		for i, x := range t {
			out[i] = maskViewerParamValue(r, key, x, hints...)
		}
		return out
	default:
		return v
	}
}

// maskViewerNoteParams 脱敏结构化备注参数：路径键只留文件名，错误描述里出现的已知路径
// 一并替换为文件名；仅对只读访客。
func maskViewerNoteParams(r *http.Request, params map[string]any, hints ...string) map[string]any {
	if len(params) == 0 || !GatewayViewer(r) {
		return params
	}
	out := make(map[string]any, len(params))
	for k, v := range params {
		out[k] = maskViewerParamValue(r, k, v, hints...)
	}
	return out
}

// maskViewerNoteParts 逐段脱敏结构化备注：文本与参数都不向只读访客暴露绝对路径。
func maskViewerNoteParts(r *http.Request, parts []intake.NotePart, hints ...string) []interface{} {
	if len(parts) == 0 {
		return nil
	}
	out := make([]interface{}, 0, len(parts))
	for _, p := range parts {
		part := map[string]any{"note_code": p.Code, "text": maskViewerNoteText(r, p.Text, hints...)}
		if cleaned := maskViewerNoteParams(r, p.Params, hints...); len(cleaned) > 0 {
			part["note_params"] = cleaned
		}
		out = append(out, part)
	}
	return out
}

// intakeLibFields 回填曲库现值：状态、歌词、自动处理次数与标签现值。
func intakeLibFields(r *http.Request, o map[string]any, t map[string]any) {
	o["in_library"] = true
	o["track_status"] = core.Str(t["status"])
	o["lrc"] = core.Str(t["lrc_path"]) != "" || core.Str(t["inline_key"]) != ""
	o["auto_at"] = core.NumOr(t["auto_at"], 0)
	o["auto_try"] = core.NumOr(t["auto_try"], 0)
	issues := t["issues"]
	if GatewayViewer(r) {
		// TrackForViewer 会递归脱敏 issues[].extra；不能直接把曲库原始 issues
		// 交给访客，否则 target_lrc/backup 里的绝对路径会从最近入库接口漏出。
		issues = app.TrackForViewer(model.TrackFromObj(t)).Issues
	}
	o["issues"] = issues
	o["album"] = core.Str(t["album"])
	// 工作台要显示改标签后的标题：tag_title 是文件里的真实标题，name 是入库时
	// 的文件名，改完标题后 name 不会变，只回填 name 会看着像没保存。
	title := core.Str(t["tag_title"])
	if title == "" {
		title = core.Str(t["name"])
	}
	o["title"] = title
	// 工作台改标签要拿库里现值回填（文件标签与曲库索引同源，扫描后一致）。
	o["tag_title"] = core.Str(t["tag_title"])
	o["tag_artist"] = core.Str(t["tag_artist"])
	o["tag_album"] = core.Str(t["tag_album"])
	o["album_artist_tag"] = core.Str(t["album_artist_tag"])
	o["artist"] = core.Str(t["artist"])
	o["track_no"] = core.Str(t["track_no"])
	o["disc"] = core.Str(t["disc"])
}
