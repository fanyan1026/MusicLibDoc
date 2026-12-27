package httpapi

// HTTP 协议工具：JSON 响应与缓存头、错误码响应、请求体解码（含大小上限）、CSV 单元。
// 静态资源 ETag 见 server_static_hash.go，曲库统计见 server_stats.go。

import (
	"bytes"
	"container/list"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"

	"github.com/fanyan1026/MusicLibDoc/internal/app"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
)

func WriteJSON(w http.ResponseWriter, code int, v interface{}) {
	writeJSON(w, code, v, "no-store")
}

// encodeJSONBody 把响应编码成字节：编码失败时不发出任何半截正文。
func encodeJSONBody(v interface{}) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func writeJSON(w http.ResponseWriter, code int, v interface{}, cacheControl string) {
	// 先编码到 buffer 再落盘：直接在 ResponseWriter 上 Encode 时，编码失败会
	// 已经发出 200 和半截 JSON，客户端拿到一段无法解析的响应。代价是整份响应
	// 多占一倍内存（曲库视图这类大响应尤其明显），换来的是「要么完整、要么
	// 500 + 结构化错误」的确定语义。
	body, err := encodeJSONBody(v)
	if err != nil {
		code = http.StatusInternalServerError
		body, _ = encodeJSONBody(errorResponse{
			OK: false, Error: "响应序列化失败", Message: "响应序列化失败：" + err.Error(),
			Code: "response_encode_failed", Params: core.DetailTextParams(err.Error()),
		})
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", cacheControl)
	w.WriteHeader(code)
	_, _ = w.Write(body) // #nosec G705 -- 响应已被 JSON 编码，Content-Type 为 application/json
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

// contentTag 对正文做 FNV-1a 摘要，作为 ETag 的内容维度。
func contentTag(b []byte) string {
	const offset64 = 14695981039346656037
	const prime64 = 1099511628211
	h := uint64(offset64)
	for _, c := range b {
		h ^= uint64(c)
		h *= prime64
	}
	return fmt.Sprintf("%x", h)
}

// jsonBodyCache 缓存最近成功编码的响应正文与 ETag（小容量 LRU），避免条件请求 304
// 仍然全量序列化并哈希整个曲库 JSON。key 是调用方传入的内容维度标签：
// 曲库修订号、数据版本、viewer/skeleton 和用户身份都已编进标签，标签变化
// 即缓存失效。保留少量条目，让 /api/library 与 /api/tracks 交替请求时不会
// 互相把对方踢掉，同时把常驻内存限制固定条数。
const jsonBodyCacheMax = 4

var jsonBodyCache = newJSONBodyLRU(jsonBodyCacheMax)

type jsonBodyLRU struct {
	mu    sync.Mutex
	max   int
	items map[string]*list.Element
	order *list.List
}

type jsonBodyEntry struct {
	key  string
	body []byte
	tag  string
}

func newJSONBodyLRU(max int) *jsonBodyLRU {
	return &jsonBodyLRU{max: max, items: make(map[string]*list.Element, max), order: list.New()}
}

func (c *jsonBodyLRU) get(key string) ([]byte, string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.items[key]; ok {
		c.order.MoveToFront(el)
		e := el.Value.(jsonBodyEntry)
		return e.body, e.tag, true
	}
	return nil, "", false
}

func (c *jsonBodyLRU) put(key string, body []byte, tag string) {
	if c.max <= 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.items[key]; ok {
		el.Value = jsonBodyEntry{key: key, body: body, tag: tag}
		c.order.MoveToFront(el)
		return
	}
	el := c.order.PushFront(jsonBodyEntry{key: key, body: body, tag: tag})
	c.items[key] = el
	for c.order.Len() > c.max {
		oldest := c.order.Back()
		if oldest == nil {
			break
		}
		c.order.Remove(oldest)
		delete(c.items, oldest.Value.(jsonBodyEntry).key)
	}
}

func (c *jsonBodyLRU) len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.items)
}

func cachedJSONBody(v interface{}, etag string) (body []byte, tag string, err error) {
	if body, tag, ok := jsonBodyCache.get(etag); ok {
		return body, tag, nil
	}

	body, err = encodeJSONBody(v)
	if err != nil {
		return nil, "", err
	}
	// 正文摘要参与 ETag：调用方给的 revision / dataVersion 都是进程内计数器，
	// 重启后归零；只凭计数器，扫描前「空曲库」和扫描后「有专辑」可能拿到同一个
	// 标签，浏览器 304 之后继续沿用旧正文（列表刷不出来）。带上正文摘要后，
	// 内容一变标签必变，缓存只在真正相同时命中。
	tag = weakETag(etag, contentTag(body))
	jsonBodyCache.put(etag, body, tag)
	return body, tag, nil
}

func WriteJSONCacheable(w http.ResponseWriter, r *http.Request, code int, v interface{}, etag string) {
	if etag == "" {
		WriteJSON(w, code, v)
		return
	}
	body, tag, err := cachedJSONBody(v, etag)
	if err != nil {
		writeJSON(w, code, v, "no-store")
		return
	}
	w.Header().Set("ETag", tag)
	// 同一 ETag 对匿名、登录用户、普通访客可能不同（viewer 过滤会剥掉部署
	// 路径）。飞牛网关模式下身份来自 X-Trim-Userid / X-Trim-Isadmin 请求头，
	// 没有会话 Cookie：只声明 Vary: Cookie 对中间/共享缓存是无效的，viewer
	// 可能直接命中管理员的缓存条目并拿到未裁剪的 album_dir。这里三个维度都
	// 声明，同时把 Cache-Control 收到 private，双层保证共享缓存不会串号。
	w.Header().Add("Vary", "Cookie")
	w.Header().Add("Vary", "X-Trim-Userid")
	w.Header().Add("Vary", "X-Trim-Isadmin")
	w.Header().Add("Vary", "X-Trim-Username")
	if r != nil && ifNoneMatch(r.Header.Get("If-None-Match"), tag) {
		w.Header().Set("Cache-Control", cachePrivateNoCache)
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", cachePrivateNoCache)
	w.WriteHeader(code)
	_, _ = w.Write(body) // #nosec G705 -- 响应已被 JSON 编码，Content-Type 为 application/json
}

// cachePrivateNoCache 只允许浏览器（单用户）缓存，且每次使用前必须回源验证。
const cachePrivateNoCache = "private, no-cache"

// errorResponse 是统一错误响应体。params 仅在确实有内容时输出，保持旧协议。
// kind 是「界面怎么处理」的分类（transient/manual/fatal），与 code 并列；
// 未登记分类的码不输出该字段，前端据此仍按 code 走原有分支。
type errorResponse struct {
	OK      bool   `json:"ok"`
	Error   string `json:"error"`
	Message string `json:"message"`
	Code    string `json:"code"`
	Kind    string `json:"kind,omitempty"`
	Params  any    `json:"params,omitempty"`
}

// WriteErrC 在保留中文 error/message 兼容字段的同时给出稳定 code 和参数，
// 前端据此做本地化；老客户端仍可直接显示中文兜底。
// 所有错误响应都必须带 code；不再提供只写中文的 WriteErr，避免新代码绕过本地化。
func WriteErrC(w http.ResponseWriter, status int, code, msg string, params any) {
	resp := errorResponse{OK: false, Error: msg, Message: msg, Code: code}
	// kind 只对已复核过语义的错误码输出：它决定界面给不给「重试」，
	// 猜测分类比不给更糟，未登记的码保持旧行为（只看 code）。
	if kind, ok := core.ErrKindOf(code); ok {
		resp.Kind = string(kind)
	}
	switch p := params.(type) {
	case nil:
	case app.TagEditFailParams:
		if p.Detail != "" && p.DetailCode == "" {
			p.DetailCode = core.InternalDetailCode
		}
		if p != (app.TagEditFailParams{}) {
			resp.Params = p
		}
	case map[string]any:
		p = core.EnsureDetailCode(p)
		if len(p) > 0 {
			resp.Params = p
		}
	case model.NoteParams:
		cleaned := model.NoteParams(core.EnsureDetailCode(map[string]any(p)))
		if len(cleaned) > 0 {
			resp.Params = cleaned
		}
	case json.RawMessage:
		if len(p) > 0 {
			resp.Params = p
		}
	default:
		resp.Params = p
	}
	WriteJSON(w, status, resp)
}

// WriteErrE 优先使用领域错误自带的 code/params；没有包装的错误退回
// fallbackCode，原文仍放在 message 和 params.detail 里供排查。
func WriteErrE(w http.ResponseWriter, status int, err error, fallbackCode string) {
	if ae, ok := core.AppErrorOf(err); ok {
		WriteErrC(w, status, ae.Code, ae.Error(), ae.Params)
		return
	}
	msg := err.Error()
	WriteErrC(w, status, fallbackCode, msg, model.NoteParams{"detail": msg})
}

// tagDetail 保留 HTTP 侧入口，规则在 app 层统一维护。
func tagDetail(err error) app.TagEditFailParams { return app.TagDetail(err) }

// causeDetail 把底层 DetailError 的稳定码带进 params.detail_code；调用方保留
// 自己的外层 code（例如 lyrics_write_failed），只把「为什么失败」交给前端本地化。
func causeDetail(err error) model.NoteParams {
	return model.NoteParams(core.DetailParams(err))
}

const MaxRequestBodyBytes = 4 << 20

// MaxCoverBodyBytes 放宽给「带内嵌封面 data URL」的标签编辑端点：
// media.CoverEmbedMax = 12MB 原图，base64 后膨胀 4/3 ≈ 16MB，再加 JSON 其余
// 字段，24MiB 才能让「前端承诺 12MB」真实可达；普通 4MiB 限流不变。
const MaxCoverBodyBytes = 24 << 20

// RequestBody 是 HTTP JSON 对象请求体的传输层容器：各端点字段差异大，
// 由 handler 按路由解析成类型化命令；业务层不接收该类型。
type RequestBody map[string]any

func ReadBody(r *http.Request) (RequestBody, int, error) {
	return ReadBodyWithLimit(r, MaxRequestBodyBytes)
}

// ReadBodyWithLimit 同 ReadBody，但按调用方传入的限额读取。超限统一按 413 拒绝。
func ReadBodyWithLimit(r *http.Request, max int64) (RequestBody, int, error) {
	body, err := io.ReadAll(io.LimitReader(r.Body, max+1))
	if err != nil {
		return nil, http.StatusBadRequest, core.NewAppError("body_read_failed", "读取请求体失败", model.NoteParams{"detail": err.Error()})
	}
	if len(body) > int(max) {
		return nil, http.StatusRequestEntityTooLarge, core.NewAppError("body_too_large", fmt.Sprintf("请求体不能超过 %d MiB", max>>20), model.NoteParams{"limit_mb": max >> 20})
	}
	body = bytes.TrimSpace(body)
	if len(body) == 0 {
		return RequestBody{}, 0, nil
	}
	var out RequestBody
	if err := json.Unmarshal(body, &out); err != nil || out == nil {
		detail := "null"
		if err != nil {
			detail = err.Error()
		}
		return nil, http.StatusBadRequest, core.NewAppError("body_invalid_json", "请求体必须是一个有效的 JSON 对象，且不能包含尾随数据", model.NoteParams{"detail": detail})
	}
	return out, 0, nil
}

func ReadBodyOrReject(w http.ResponseWriter, r *http.Request) (RequestBody, bool) {
	body, status, err := ReadBody(r)
	if err != nil {
		WriteErrE(w, status, err, "bad_request")
		return nil, false
	}
	return body, true
}

// ReadBodyOrRejectLimit 同 ReadBodyOrReject，用于带封面 data URL 的端点。
func ReadBodyOrRejectLimit(w http.ResponseWriter, r *http.Request, max int64) (RequestBody, bool) {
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

func TrackHasInfo(t model.Track) bool {
	for _, i := range scan.IssueList(t.Obj()) {
		if core.Str(i["level"]) == "info" {
			return true
		}
	}
	return false
}
