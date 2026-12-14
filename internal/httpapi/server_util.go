package httpapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
	"github.com/fanyan1026/MusicLibDoc/internal/tagio"
)

func WriteJSON(w http.ResponseWriter, code int, v interface{}) {
	writeJSON(w, code, v, "no-store")
}

func writeJSON(w http.ResponseWriter, code int, v interface{}, cacheControl string) {
	// 先编码到 buffer 再落盘：直接在 ResponseWriter 上 Encode 时，编码失败会
	// 已经发出 200 和半截 JSON，客户端拿到一段无法解析的响应。代价是整份响应
	// 多占一倍内存（曲库视图这类大响应尤其明显），换来的是「要么完整、要么
	// 500 + 结构化错误」的确定语义。
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		buf.Reset()
		code = http.StatusInternalServerError
		enc = json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		_ = enc.Encode(core.Obj{
			"ok": false, "error": "响应序列化失败", "message": "响应序列化失败：" + err.Error(),
			"code": "response_encode_failed", "params": core.DetailTextParams(err.Error()),
		})
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", cacheControl)
	w.WriteHeader(code)
	_, _ = w.Write(buf.Bytes())
}

// weakETag 生成弱 ETag：只声明语义等价，不追求逐字节一致。
// 用 FNV-1a 而不是 crypto/sha256，是因为标签只在进程内比较，不需要抗碰撞强度。
func weakETag(parts ...string) string {
	const offset64 = 14695981039346656037
	const prime64 = 1099511628211
	h := uint64(offset64)
	for _, p := range parts {
		for i := 0; i < len(p); i++ {
			h ^= uint64(p[i])
			h *= prime64
		}
		h ^= uint64('|')
		h *= prime64
	}
	return "W/\"" + fmt.Sprintf("%x", h) + "\""
}

// ifNoneMatch 判断 If-None-Match 是否命中。按 RFC 9110 处理逗号列表与 W/ 前缀。
// 特别注意 "*" 不当作命中：GET 上的 "*" 语义是「资源存在就 304」，一旦网关或
// 中间层把条件头改写成 "*"（飞牛网关实测会这样），照字面返回 304 会让浏览器
// 在数据已更新后继续使用旧缓存。宁可多发一次完整响应，也不返回错误的 304。
func ifNoneMatch(header, etag string) bool {
	if header == "" {
		return false
	}
	bare := strings.TrimPrefix(etag, "W/")
	for _, raw := range strings.Split(header, ",") {
		t := strings.TrimSpace(raw)
		if t == "" || t == "*" {
			continue
		}
		if strings.TrimPrefix(t, "W/") == bare {
			return true
		}
	}
	return false
}

// boolMark 把布尔维度（只读访客与否）编进 ETag，避免两种身份的响应共用标签。
func boolMark(v bool) string {
	if v {
		return "v"
	}
	return "u"
}

// cacheableStatic 判断静态资源是否要按「每次回来验证」处理。
func cacheableStatic(p string) bool {
	switch path.Ext(p) {
	case ".html", ".js", ".mjs", ".css", "":
		return true
	}
	return false
}

// staticRelPath 把请求路径换成 embed.FS 内的相对路径；目录、越界路径返回 false。
func staticRelPath(p string) (string, bool) {
	clean := path.Clean("/" + p)
	if clean == "/" || strings.Contains(clean, "..") {
		return "", false
	}
	return strings.TrimPrefix(clean, "/"), true
}

// staticETag 给 embed.FS 里的静态文件算弱 ETag，并按路径缓存。
// embed.FS 没有修改时间，http.FileServer 也不生成 ETag，配合 no-cache 就等于
// 每次打开页面都把所有脚本整包重传；前端拆成原生 ES module 后变成上百个文件，
// 这个代价被放大。内容没变就回 304，升级后内容变了标签自然变化。
func staticETag(assets fs.FS, rel string, cache *sync.Map) (string, bool) {
	if v, ok := cache.Load(rel); ok {
		tag, _ := v.(string)
		return tag, tag != ""
	}
	b, err := fs.ReadFile(assets, rel)
	if err != nil {
		// 读不到（目录、不存在）记空串，交给 FileServer 走它自己的 404。
		cache.Store(rel, "")
		return "", false
	}
	tag := weakETag(VERSION, rel, string(b))
	cache.Store(rel, tag)
	return tag, true
}

// WriteJSONCacheable 用于可重复读取的派生视图（曲库视图、曲目列表）：
// 带 ETag + private,no-cache，客户端下次带 If-None-Match 就能拿到 304，省掉
// 整包序列化与传输。no-cache 表示「可以存，但每次使用前必须回来验证」，
// 与 no-store 不同；private 表示「只准存进单用户缓存（浏览器）」，共享缓存
// 根本不落盘。
func WriteJSONCacheable(w http.ResponseWriter, r *http.Request, code int, v interface{}, etag string) {
	if etag == "" {
		WriteJSON(w, code, v)
		return
	}
	w.Header().Set("ETag", etag)
	// 同一 ETag 对匿名、登录用户、普通访客可能不同（viewer 过滤会剥掉部署
	// 路径）。飞牛网关模式下身份来自 X-Trim-Userid / X-Trim-Isadmin 请求头，
	// 没有会话 Cookie：只声明 Vary: Cookie 对中间/共享缓存是无效的，viewer
	// 可能直接命中管理员的缓存条目并拿到未裁剪的 album_dir。这里三个维度都
	// 声明，同时把 Cache-Control 收到 private，双层保证共享缓存不会串号。
	w.Header().Add("Vary", "Cookie")
	w.Header().Add("Vary", "X-Trim-Userid")
	w.Header().Add("Vary", "X-Trim-Isadmin")
	if r != nil && ifNoneMatch(r.Header.Get("If-None-Match"), etag) {
		w.Header().Set("Cache-Control", cachePrivateNoCache)
		w.WriteHeader(http.StatusNotModified)
		return
	}
	writeJSON(w, code, v, cachePrivateNoCache)
}

// cachePrivateNoCache 只允许浏览器（单用户）缓存，且每次使用前必须回源验证。
const cachePrivateNoCache = "private, no-cache"

// WriteErrC 在保留中文 error/message 兼容字段的同时给出稳定 code 和参数，
// 前端据此做本地化；老客户端仍可直接显示中文兜底。
// 所有错误响应都必须带 code；不再提供只写中文的 WriteErr，避免新代码绕过本地化。
func WriteErrC(w http.ResponseWriter, status int, code, msg string, params core.Obj) {
	params = core.EnsureDetailCode(params)
	v := core.Obj{"ok": false, "error": msg, "message": msg, "code": code}
	if len(params) > 0 {
		v["params"] = params
	}
	WriteJSON(w, status, v)
}

// WriteErrE 优先使用领域错误自带的 code/params；没有包装的错误退回
// fallbackCode，原文仍放在 message 和 params.detail 里供排查。
func WriteErrE(w http.ResponseWriter, status int, err error, fallbackCode string) {
	if ae, ok := core.AppErrorOf(err); ok {
		WriteErrC(w, status, ae.Code, ae.Error(), ae.Params)
		return
	}
	msg := err.Error()
	WriteErrC(w, status, fallbackCode, msg, core.Obj{"detail": msg})
}

// tagDetail 把 tagio 的行为契约错误翻译成 detail_code + 字段参数；前端据此
// 本地化详情，detail 原文继续保留给日志和老客户端。
func tagDetail(err error) core.Obj {
	p := core.Obj{"detail": err.Error(), "detail_code": "tagio_error"}
	if te := tagio.AsError(err); te != nil {
		p["detail_code"] = "tagio_" + string(te.Kind)
		if te.Format != "" {
			p["format"] = te.Format
		}
		if te.Field != "" {
			p["field"] = te.Field
		}
	}
	return p
}

// causeDetail 把底层 DetailError 的稳定码带进 params.detail_code；调用方保留
// 自己的外层 code（例如 lyrics_write_failed），只把「为什么失败」交给前端本地化。
func causeDetail(err error) core.Obj {
	return core.DetailParams(err)
}

// CSVCell 防止 CSV 公式注入：Excel/表格软件会把以 = + - @ 或制表符开头的单元格当公式执行。
func CSVCell(s string) string {
	// 用 utf8.DecodeRuneInString 取真正的首字符：rune(s[0]) 是把首字节当码点，
	// 多字节字符虽然恰好不会误判，但语义是错的。全角 ＝＋－＠ 一并拦截，部分
	// 表格软件会把它们同样当成公式起始。
	if s != "" {
		if r, _ := utf8.DecodeRuneInString(s); strings.ContainsRune("=+-@\t\r＝＋－＠", r) {
			s = "'" + s
		}
	}
	return "\"" + strings.ReplaceAll(s, "\"", "\"\"") + "\""
}

const MaxRequestBodyBytes = 4 << 20

// MaxCoverBodyBytes 放宽给「带内嵌封面 data URL」的标签编辑端点：
// media.CoverEmbedMax = 12MB 原图，base64 后膨胀 4/3 ≈ 16MB，再加 JSON 其余
// 字段，24MiB 才能让「前端承诺 12MB」真实可达；普通 4MiB 限流不变。
const MaxCoverBodyBytes = 24 << 20

func ReadBody(r *http.Request) (core.Obj, int, error) {
	return ReadBodyWithLimit(r, MaxRequestBodyBytes)
}

// ReadBodyWithLimit 同 ReadBody，但按调用方传入的限额读取。超限统一按 413 拒绝。
func ReadBodyWithLimit(r *http.Request, max int64) (core.Obj, int, error) {
	body, err := io.ReadAll(io.LimitReader(r.Body, max+1))
	if err != nil {
		return nil, http.StatusBadRequest, core.NewAppError("body_read_failed", "读取请求体失败", core.Obj{"detail": err.Error()})
	}
	if len(body) > int(max) {
		return nil, http.StatusRequestEntityTooLarge, core.NewAppError("body_too_large", fmt.Sprintf("请求体不能超过 %d MiB", max>>20), core.Obj{"limit_mb": max >> 20})
	}
	body = bytes.TrimSpace(body)
	if len(body) == 0 {
		return core.Obj{}, 0, nil
	}
	var out core.Obj
	if err := json.Unmarshal(body, &out); err != nil || out == nil {
		detail := "null"
		if err != nil {
			detail = err.Error()
		}
		return nil, http.StatusBadRequest, core.NewAppError("body_invalid_json", "请求体必须是一个有效的 JSON 对象，且不能包含尾随数据", core.Obj{"detail": detail})
	}
	return out, 0, nil
}

func ReadBodyOrReject(w http.ResponseWriter, r *http.Request) (core.Obj, bool) {
	body, status, err := ReadBody(r)
	if err != nil {
		WriteErrE(w, status, err, "bad_request")
		return nil, false
	}
	return body, true
}

// ReadBodyOrRejectLimit 同 ReadBodyOrReject，用于带封面 data URL 的端点。
func ReadBodyOrRejectLimit(w http.ResponseWriter, r *http.Request, max int64) (core.Obj, bool) {
	body, status, err := ReadBodyWithLimit(r, max)
	if err != nil {
		WriteErrE(w, status, err, "bad_request")
		return nil, false
	}
	return body, true
}

// SameStringList 比较两份字符串列表是否包含同样的行（顺序无关）。
// 用于判断设置页送来的 artist_aliases 是否真的变化，避免无谓地重置曲库视图缓存。
func SameStringList(a, b interface{}) bool {
	count := map[string]int{}
	for _, s := range core.ParseStringList(a) {
		s = strings.TrimSpace(s)
		if s != "" {
			count[s]++
		}
	}
	for _, s := range core.ParseStringList(b) {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		count[s]--
		if count[s] < 0 {
			return false
		}
	}
	for _, n := range count {
		if n != 0 {
			return false
		}
	}
	return true
}

func TrackHasInfo(rec core.Obj) bool {
	for _, i := range scan.IssueList(rec) {
		if core.Str(i["level"]) == "info" {
			return true
		}
	}
	return false
}

// statsCache 让 /api/status 这种高频轮询接口不必每次都在 dbRead 读锁里跑完整
// 遍历：统计结果随曲库版本号缓存，只有数据真的变了才重算。TrackHasInfo →
// scan.IssueList 每首都分配一次切片，万级曲库把这段压在读锁里会拖慢写者
// （保存标签、扫描）。
var statsCache struct {
	mu      sync.Mutex
	ready   bool
	version uint64
	stats   core.Obj
}

// StatsSnapshot 返回当前曲库统计。命中缓存时只做一次浅拷贝（统计对象只有
// 扁平标量），未命中时在 dbRead 里算一次并缓存。
func StatsSnapshot() core.Obj {
	ver := store.DataVersion()
	statsCache.mu.Lock()
	if statsCache.ready && statsCache.version == ver {
		st := statsCopy(statsCache.stats)
		statsCache.mu.Unlock()
		return st
	}
	// 重算放在锁内：并发轮询时只有一个请求遍历曲库，其余排队拿同一个结果，
	// 比 N 个轮询各自把读锁占满一遍更省。版本号只增不减，若这里读到的仍是
	// 旧版本，下次调用会发现版本不一致而重算，不会长期返回过期统计。
	var st core.Obj
	store.DbRead(func(db core.Obj) {
		st = ComputeStats(db)
	})
	statsCache.stats, statsCache.version, statsCache.ready = st, ver, true
	st = statsCopy(st)
	statsCache.mu.Unlock()
	return st
}

func statsCopy(in core.Obj) core.Obj {
	out := make(core.Obj, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

// ComputeStats 遍历曲库统计各状态数量。调用方已持有 dbRead 读锁时不要再在这里
// 取读锁（RWMutex 读者递归会在写者等待时互等）；HTTP 侧统一走 StatsSnapshot。
func ComputeStats(db core.Obj) core.Obj {
	// 必须在调用方已持有的 dbRead 回调内只读传入的 db，不能在这里再调用
	// jobs.TrackList()/dbRead：Go RWMutex 不允许读者在写者等待时递归获取读锁，
	// 否则 /api/status 会和一笔 saveTrack/ReplaceDB 永久互等。
	tracks := store.DbTracks(db)
	st := core.Obj{"tracks": 0, "missing": 0, "bad": 0, "warn": 0, "info": 0, "ok": 0,
		"orphan_lrc": 0, "instrumental": 0}
	missing, bad, warn, info, ok, inst, trackCount := 0, 0, 0, 0, 0, 0, 0
	for _, tv := range tracks {
		t, isObj := tv.(core.Obj)
		if !isObj {
			continue
		}
		trackCount++
		hasLrc := core.Str(t["lrc_path"]) != ""
		isInst, _ := t["instrumental"].(bool)
		noLrc := !hasLrc && !isInst
		if noLrc {
			missing++
		}
		switch core.Str(t["status"]) {
		case "bad":
			bad++
		case "warn":
			warn++
		default:
			if TrackHasInfo(t) {
				info++
			} else if !noLrc {
				// 缺歌词的曲目已经计入 missing，不能再算 ok：否则前端把 ok 当
				// 「正常」，会出现「正常 + 缺歌词 > 总曲目数」。纯音乐没歌词是
				// 常态，仍算 ok。
				ok++
			}
		}
		if isInst {
			inst++
		}
	}
	st["tracks"] = trackCount
	st["missing"], st["bad"], st["warn"], st["info"], st["ok"], st["instrumental"] = missing, bad, warn, info, ok, inst
	if v, ok := db["orphans"]; ok {
		switch x := v.(type) {
		case []interface{}:
			st["orphan_lrc"] = len(x)
		case []string:
			st["orphan_lrc"] = len(x)
		}
	}
	if v, ok := db["updated"]; ok {
		st["updated"] = v
	}
	return st
}

// MergeSameTimeForPlay：把同一时间戳的连续两行并成一条多行文本（英文在上、中文在下）。
func MergeSameTimeForPlay(entries []core.Entry) []interface{} {
	var out []interface{}
	i := 0
	for i < len(entries) {
		e := entries[i]
		text := e.Text
		if i+1 < len(entries) && entries[i+1].Start == e.Start {
			text = e.Text + "\n" + entries[i+1].Text
			i += 2
		} else {
			i++
		}
		out = append(out, core.Obj{"t": e.Start, "text": text})
	}
	return out
}

var startedAt = time.Now()
