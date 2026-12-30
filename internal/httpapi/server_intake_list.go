package httpapi

// 最近入库的查询解析与条目组装。

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"os"
	"strconv"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/app"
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

// intakeNotePartView 是最近入库条目里的一段结构化备注。
type intakeNotePartView struct {
	NoteCode   string           `json:"note_code"`
	Text       string           `json:"text"`
	NoteParams model.NoteParams `json:"note_params,omitempty"`
}

// intakeItemView 是最近入库列表的单条记录；可空字段用指针保留「字段存在但值为空」的旧协议。
type intakeItemView struct {
	ID             string               `json:"id"`
	At             int64                `json:"at"`
	Source         string               `json:"source"`
	Src            string               `json:"src"`
	Dst            string               `json:"dst"`
	Size           int64                `json:"size"`
	SizeUnknown    bool                 `json:"size_unknown,omitempty"`
	Path           string               `json:"path"`
	Status         string               `json:"status"`
	Note           string               `json:"note"`
	Review         string               `json:"review"`
	JobID          string               `json:"job_id"`
	AlbumKey       string               `json:"album_key"`
	NoteParts      []intakeNotePartView `json:"note_parts,omitempty"`
	AlbumCount     *int                 `json:"album_count,omitempty"`
	Sidecars       []string             `json:"sidecars,omitempty"`
	FileMissing    bool                 `json:"file_missing,omitempty"`
	InLibrary      bool                 `json:"in_library,omitempty"`
	PathLocked     bool                 `json:"path_locked,omitempty"`
	TrackStatus    *string              `json:"track_status,omitempty"`
	Lrc            *bool                `json:"lrc,omitempty"`
	AutoAt         *float64             `json:"auto_at,omitempty"`
	AutoTry        *float64             `json:"auto_try,omitempty"`
	Issues         *any                 `json:"issues,omitempty"`
	Album          *string              `json:"album,omitempty"`
	Title          *string              `json:"title,omitempty"`
	TagTitle       *string              `json:"tag_title,omitempty"`
	TagArtist      *string              `json:"tag_artist,omitempty"`
	TagAlbum       *string              `json:"tag_album,omitempty"`
	AlbumArtistTag *string              `json:"album_artist_tag,omitempty"`
	Artist         *string              `json:"artist,omitempty"`
	TrackNo        *string              `json:"track_no,omitempty"`
	Disc           *string              `json:"disc,omitempty"`
}

func intakeStrPtr(s string) *string   { return &s }
func intakeBoolPtr(b bool) *bool      { return &b }
func intakeNumPtr(n float64) *float64 { return &n }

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
func intakeTracksByPath() map[string]model.Track {
	tracks := map[string]model.Track{}
	store.DbRead(func(lib *model.Library) {
		for _, t := range lib.Tracks {
			if t.Path != "" {
				tracks[t.Path] = t
			}
		}
	})
	return tracks
}

// intakeItem 把一条账本记录转成前端条目，命中曲库时再补曲目状态。
func intakeItem(r *http.Request, e intake.Entry, albumCounts map[string]int, tracks map[string]model.Track) intakeItemView {
	// 备注文本与结构化参数里可能嵌着 src/dst 绝对路径：连同顶层路径字段一起，
	// 对只读访客脱敏，避免访客从备注反推出音乐库/待整理目录的绝对路径。
	hints := append([]string{e.Src, e.Dst}, e.Sidecars...)
	o := intakeItemView{
		ID: e.ID, At: e.At, Source: e.Source,
		Src: viewerPath(r, e.Src), Dst: viewerPath(r, e.Dst),
		// Size=-1 是「未知大小」的旧账本哨兵，不能当字节数暴露给导出/前端。
		Size: max(e.Size, 0), SizeUnknown: e.Size < 0,
		// path 是前端「改标签 / 改路径」用的当前文件路径。接口早期只给 dst，
		// 工作台按 path 禁用按钮，导致最近入库的「改标签」永远点不动。
		Path:   viewerPath(r, e.Dst),
		Status: e.Status, Note: maskViewerNoteText(r, e.Note, hints...), Review: e.Review,
		JobID: e.JobID,
		// 崩溃恢复待核对项不能确认目标文件归属：前端隐藏改标签/改路径/撤销，
		// 只保留确认与忽略；后端入口也会再次拒绝。
		PathLocked: !intake.IsPathActionable(e),
	}
	if len(e.NoteParts) > 0 {
		o.NoteParts = maskViewerNoteParts(r, e.NoteParts, hints...)
	}
	key := intakeAlbumKey(e.Dst)
	// album_key 用来把同一专辑目录的条目归到一起。管理员仍拿完整路径兼容旧前端；
	// 只读访客只能拿到按目录派生的稳定哈希，避免从最近入库列表推出音乐库绝对路径。
	o.AlbumKey = viewerAlbumKey(r, key)
	if n := albumCounts[key]; n > 0 {
		o.AlbumCount = &n
	}
	if len(e.Sidecars) > 0 {
		// 只报文件名：完整路径对用户没意义，还占屏幕。
		names := make([]string, 0, len(e.Sidecars))
		for _, sc := range e.Sidecars {
			names = append(names, pathBaseName(sc))
		}
		o.Sidecars = names
	}
	if t, ok := tracks[e.Dst]; ok {
		// 库里记录还在但文件已经被撤走/手删：索引是旧的，不能报成“已入库”。
		if _, err := os.Stat(e.Dst); err == nil {
			intakeLibFields(r, &o, t)
		} else {
			o.FileMissing = true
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

// pathBaseName 保留包内兼容入口，跨平台取文件名规则归 app。
func pathBaseName(p string) string {
	return app.PathBaseName(p)
}

// maskViewerNoteText 把备注自由文本里出现的绝对路径替换成文件名；仅对只读访客，
// 管理员/本机登录原样保留便于诊断。hints 内已知路径优先替换，再按任意绝对路径形态兜底。
func maskViewerNoteText(r *http.Request, text string, hints ...string) string {
	if text == "" || !GatewayViewer(r) {
		return text
	}
	return app.MaskNoteText(text, hints...)
}

// maskNoteText 保留包内兼容入口，路径脱敏规则归 app。
func maskNoteText(text string, hints ...string) string {
	return app.MaskNoteText(text, hints...)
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
		return maskViewerNoteParams(r, model.NoteParams(t), hints...)
	case model.NoteParams:
		return maskViewerNoteParams(r, t, hints...)
	case []interface{}:
		out := make([]interface{}, len(t))
		for i, x := range t {
			out[i] = maskViewerParamValue(r, key, x, hints...)
		}
		return out
	case []string:
		out := make([]string, len(t))
		for i, x := range t {
			if s, ok := maskViewerParamValue(r, key, x, hints...).(string); ok {
				out[i] = s
			} else {
				out[i] = x
			}
		}
		return out
	case []model.NoteParams:
		out := make([]model.NoteParams, len(t))
		for i, x := range t {
			out[i] = maskViewerNoteParams(r, x, hints...)
		}
		return out
	default:
		return v
	}
}

// maskViewerNoteParams 脱敏结构化备注参数：路径键只留文件名，错误描述里出现的已知路径
// 一并替换为文件名；仅对只读访客。
func maskViewerNoteParams(r *http.Request, params model.NoteParams, hints ...string) model.NoteParams {
	if len(params) == 0 || !GatewayViewer(r) {
		return params
	}
	out := make(model.NoteParams, len(params))
	for k, v := range params {
		out[k] = maskViewerParamValue(r, k, v, hints...)
	}
	return out
}

// maskViewerNoteParts 逐段脱敏结构化备注：文本与参数都不向只读访客暴露绝对路径。
func maskViewerNoteParts(r *http.Request, parts []intake.NotePart, hints ...string) []intakeNotePartView {
	if len(parts) == 0 {
		return nil
	}
	out := make([]intakeNotePartView, 0, len(parts))
	for _, p := range parts {
		part := intakeNotePartView{NoteCode: p.Code, Text: maskViewerNoteText(r, p.Text, hints...)}
		if cleaned := maskViewerNoteParams(r, p.Params, hints...); len(cleaned) > 0 {
			part.NoteParams = cleaned
		}
		out = append(out, part)
	}
	return out
}

// intakeLibFields 回填曲库现值：状态、歌词、自动处理次数与标签现值。
func intakeLibFields(r *http.Request, o *intakeItemView, t model.Track) {
	o.InLibrary = true
	o.TrackStatus = intakeStrPtr(t.Status)
	o.Lrc = intakeBoolPtr(t.LrcPath != "" || t.InlineKey != "")
	o.AutoAt = intakeNumPtr(float64(t.AutoAt))
	o.AutoTry = intakeNumPtr(float64(t.AutoTry))
	var issues any
	if t.Issues != nil {
		issues = t.Issues
	}
	if GatewayViewer(r) {
		// TrackForViewer 会递归脱敏 issues[].extra；不能直接把曲库原始 issues
		// 交给访客，否则 target_lrc/backup 里的绝对路径会从最近入库接口漏出。
		issues = app.TrackForViewer(t).Issues
	}
	o.Issues = &issues
	o.Album = intakeStrPtr(t.Album)
	// 工作台要显示改标签后的标题：tag_title 是文件里的真实标题，name 是入库时
	// 的文件名，改完标题后 name 不会变，只回填 name 会看着像没保存。
	tagTitle := t.TagTitle
	title := tagTitle
	if title == "" {
		title = t.Name
	}
	o.Title = intakeStrPtr(title)
	// 工作台改标签要拿库里现值回填（文件标签与曲库索引同源，扫描后一致）。
	o.TagTitle = intakeStrPtr(tagTitle)
	o.TagArtist = intakeStrPtr(t.TagArtist)
	o.TagAlbum = intakeStrPtr(t.TagAlbum)
	o.AlbumArtistTag = intakeStrPtr(t.AlbumArtistTag)
	o.Artist = intakeStrPtr(t.Artist)
	o.TrackNo = intakeStrPtr(t.TrackNo)
	o.Disc = intakeStrPtr(t.Disc)
}
