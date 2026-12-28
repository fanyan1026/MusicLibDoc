// Package model 是跨模块共享的类型化实体。
// 领域内部新代码优先用这里的 struct；旧 map[string]any 在边界用 FromObj/ToObj 适配。
package model

import (
	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

// LyricConfig 是歌词复检/落库需要的曲库配置子集。
// 放在 model 中供 jobs 与 albummeta 回调共享同一类型，避免跨包传整份配置 map。
type LyricConfig struct {
	Bi                   string
	WriteInstrumentalLRC bool
}

// NoteParams 是可本地化备注/执行说明的结构化键值参数；键随备注码变化，
// 但 JSON 形态固定为对象，供整理回执、入库账本与 HTTP 备注参数共享。
type NoteParams map[string]any

// JobLog 是任务过程日志的一条记录，JSON 字段名保持旧快照协议。
type JobLog struct {
	T         string     `json:"t"`
	L         string     `json:"l"`
	M         string     `json:"m"`
	LogCode   string     `json:"log_code,omitempty"`
	LogParams NoteParams `json:"log_params,omitempty"`
}

// JobEvent 是任务事件流的一条结构化事件，供前端按 seq 增量消费。
type JobEvent struct {
	Kind    string     `json:"kind"`
	Code    string     `json:"code,omitempty"`
	Message string     `json:"message,omitempty"`
	TrackID string     `json:"track_id,omitempty"`
	Name    string     `json:"name,omitempty"`
	Action  string     `json:"action,omitempty"`
	Params  NoteParams `json:"params,omitempty"`
	Seq     int        `json:"seq"`
	T       string     `json:"t"`
}

// LiveItem 是长任务运行中推给前端静默刷新的条目摘要（如专辑匹配结果）。
// 所有字段都不省略，保持旧 map 快照里数值默认 0 / 布尔默认 false 的形态。
type LiveItem struct {
	AlbumID      string  `json:"album_id"`
	Name         string  `json:"name"`
	State        string  `json:"state"`
	Source       string  `json:"source"`
	PlatformID   string  `json:"platform_id"`
	Year         float64 `json:"year"`
	TracksTotal  float64 `json:"tracks_total"`
	SongsTotal   int     `json:"songs_total"`
	Manual       bool    `json:"manual"`
	Ambiguous    bool    `json:"ambiguous"`
	VersionCount float64 `json:"version_count"`
	VersionDiff  float64 `json:"version_diff"`
}

// JobSnapshot 是 /api/job 与任务列表返回的完整任务状态视图。
// 始终输出的字段保持非空 JSON 形态；仅有消息码/标题码时输出对应参数，
// 排队任务才带 queue_pos，扫描/全自动任务才带 full（包括 false）。
type JobSnapshot struct {
	ID        string     `json:"id"`
	Title     string     `json:"title"`
	Kind      string     `json:"kind"`
	Status    string     `json:"status"`
	Stage     string     `json:"stage"`
	Progress  int        `json:"progress"`
	Total     int        `json:"total"`
	Elapsed   int        `json:"elapsed"`
	Message   string     `json:"message"`
	Logs      []JobLog   `json:"logs"`
	Summary   NoteParams `json:"summary"`
	LiveItems []LiveItem `json:"live_items"`
	Events    []JobEvent `json:"events"`
	EventSeq  int        `json:"event_seq"`
	// LogSeq 单调递增：日志追加（含环形截断）时递增，前端据此判断是否需要更新快照。
	LogSeq        int        `json:"log_seq"`
	MessageCode   string     `json:"message_code,omitempty"`
	MessageParams NoteParams `json:"message_params,omitempty"`
	TitleCode     string     `json:"title_code,omitempty"`
	TitleParams   NoteParams `json:"title_params,omitempty"`
	QueuePos      *int       `json:"queue_pos,omitempty"`
	Full          *bool      `json:"full,omitempty"`
}

// Track 是曲库索引里一条曲目的稳定视图。
// Extra 保存尚未类型化的字段，转换回 map[string]any 时不会丢字段。
type Track struct {
	ID          string `json:"id"`
	Path        string `json:"path,omitempty"`
	Rel         string `json:"rel,omitempty"`
	Name        string `json:"name,omitempty"`
	Title       string `json:"title,omitempty"`
	Artist      string `json:"artist,omitempty"`
	Album       string `json:"album,omitempty"`
	AlbumArtist string `json:"album_artist,omitempty"`
	AlbumID     string `json:"album_id,omitempty"`
	ArtistID    string `json:"artist_id,omitempty"`
	AlbumDir    string `json:"album_dir,omitempty"`
	TrackNo     string `json:"track_no,omitempty"`
	// Disc 对应曲库里的 "disc" 字段；历史 typed 曾误用 "disc_no"，读取时兼容。
	Disc string `json:"disc,omitempty"`
	// Year 保留原始值类型（历史库有数值和字符串两种），避免类型化往返改写。
	Year         any            `json:"year,omitempty"`
	Duration     float64        `json:"duration,omitempty"`
	LrcPath      string         `json:"lrc_path,omitempty"`
	LrcName      string         `json:"lrc_name,omitempty"`
	LrcEncoding  string         `json:"lrc_encoding,omitempty"`
	LrcLines     int            `json:"lrc_lines,omitempty"`
	Status       string         `json:"status,omitempty"`
	Instrumental bool           `json:"instrumental,omitempty"`
	Manual       bool           `json:"manual,omitempty"`
	Perfect      bool           `json:"perfect,omitempty"`
	Verify       *TrackVerify   `json:"verify,omitempty"`
	Issues       []Issue        `json:"issues,omitempty"`
	Extra        map[string]any `json:"-"`
	raw          map[string]any
}

// Issue 是曲目的一条检测/修复建议。
type Issue struct {
	Code   string         `json:"code"`
	Level  string         `json:"level,omitempty"`
	Detail string         `json:"detail,omitempty"`
	Fix    string         `json:"fix,omitempty"`
	Extra  map[string]any `json:"-"`
}

// TrackFromObj 把旧 map 记录转成 Track；未知字段进 Extra。
func TrackFromObj(o map[string]any) Track {
	t := Track{Extra: map[string]any{}, raw: core.CopyObj(o)}
	// "disc" 是曲库规范字段；"disc_no" 是早期 typed 误写的别名。
	if v, ok := o["disc"]; ok {
		t.Disc = core.Str(v)
	} else if v, ok := o["disc_no"]; ok {
		t.Disc = core.Str(v)
	}
	for k, v := range o {
		if trackStringField(&t, k, v) {
			continue
		}
		switch k {
		case "duration":
			t.Duration = core.NumOr(v, 0)
		case "lrc_lines":
			t.LrcLines = int(core.NumOr(v, 0))
		case "instrumental":
			t.Instrumental = core.Truthy(v)
		case "manual":
			// 旧库 manual 是 {perfect, instrumental, notbilingual} 对象，不是 bool；
			// 保留原对象，否则 typed 落库会把人工标记整块删掉。
			if m, ok := v.(map[string]any); ok {
				t.Extra["manual"] = core.CopyObj(m)
				t.Manual = len(m) > 0
			} else {
				t.Manual = core.Truthy(v)
			}
		case "perfect":
			t.Perfect = core.Truthy(v)
		case "verify":
			if m, ok := v.(map[string]any); ok {
				t.Verify = TrackVerifyFromObj(m)
				if t.Verify == nil {
					// 旧库里的空 verify:{} 语义等同缺失；从 raw 一并删掉，
					// 否则 Obj() 会把 raw 里的空对象原样吐给 API。
					delete(t.raw, "verify")
				}
			} else {
				// verify:null / 字符串 / 数组同样不是有效核对结论；不能让 raw
				// 把非法值透传到 /api/track，保持与 MarshalJSON omitempty 一致。
				delete(t.raw, "verify")
			}
		case "issues":
			t.Issues = issuesFromAny(v)
		case "year":
			t.Year = v
		default:
			t.Extra[k] = v
		}
	}
	return t
}

func issuesFromAny(v any) []Issue {
	var arr []map[string]any
	switch x := v.(type) {
	case []interface{}:
		arr = make([]map[string]any, 0, len(x))
		for _, iv := range x {
			if im, ok := iv.(map[string]any); ok {
				arr = append(arr, im)
			}
		}
	case []map[string]any:
		arr = x
	default:
		return nil
	}
	out := make([]Issue, 0, len(arr))
	for _, im := range arr {
		out = append(out, IssueFromObj(im))
	}
	return out
}

func trackStringField(t *Track, k string, v any) bool {
	switch k {
	case "id":
		t.ID = core.Str(v)
	case "path":
		t.Path = core.Str(v)
	case "rel":
		t.Rel = core.Str(v)
	case "name":
		t.Name = core.Str(v)
	case "title":
		t.Title = core.Str(v)
	case "artist":
		t.Artist = core.Str(v)
	case "album":
		t.Album = core.Str(v)
	case "album_artist":
		t.AlbumArtist = core.Str(v)
	case "album_id":
		t.AlbumID = core.Str(v)
	case "artist_id":
		t.ArtistID = core.Str(v)
	case "album_dir":
		t.AlbumDir = core.Str(v)
	case "track_no":
		t.TrackNo = core.Str(v)
	case "disc", "disc_no":
		// 由 TrackFromObj 预处理：优先 disc，兼容旧别名 disc_no。
	case "lrc_path":
		t.LrcPath = core.Str(v)
	case "lrc_name":
		t.LrcName = core.Str(v)
	case "lrc_encoding":
		t.LrcEncoding = core.Str(v)
	case "status":
		t.Status = core.Str(v)
	default:
		return false
	}
	return true
}

// Clone 返回曲目记录的深拷贝，调用方修改不会污染原记录或共享容器。
func (t Track) Clone() Track {
	c := t
	if t.Year != nil {
		c.Year = CloneValue(t.Year)
	}
	if t.Verify != nil {
		c.Verify = t.Verify.Clone()
	}
	if t.Issues != nil {
		c.Issues = make([]Issue, len(t.Issues))
		for i, is := range t.Issues {
			ci := is
			if is.Extra != nil {
				ci.Extra = CloneValue(is.Extra).(map[string]any)
			}
			c.Issues[i] = ci
		}
	}
	if t.Extra != nil {
		c.Extra = CloneValue(t.Extra).(map[string]any)
	}
	if t.raw != nil {
		c.raw = CloneValue(t.raw).(map[string]any)
	}
	return c
}

// Obj 转回 map[string]any；Extra 先铺底，已知字段覆盖。
// 默认深拷贝 raw；传 readOnly=true 时只浅层复制 raw，嵌套容器共享只读数据，
// 供十万级列表骨架构建/落库编码等确认不回写嵌套值的边界使用，调用方不得修改
// 返回值里的嵌套 map/slice。
func (t Track) Obj(readOnly ...bool) map[string]any {
	return t.obj(!(len(readOnly) > 0 && readOnly[0]))
}

func (t Track) objBase(deep bool) map[string]any {
	o := map[string]any{}
	if t.raw != nil {
		if deep {
			o = core.CopyObj(t.raw)
		} else {
			o = make(map[string]any, len(t.raw)+len(t.Extra)+24)
			for k, v := range t.raw {
				o[k] = v
			}
		}
	}
	for k, v := range t.Extra {
		o[k] = v
	}
	return o
}

func (t Track) obj(deep bool) map[string]any {
	o := t.objBase(deep)
	put := func(k string, v any) {
		if v != nil && core.Str(v) != "" {
			o[k] = v
		}
	}
	put("id", t.ID)
	put("path", t.Path)
	put("rel", t.Rel)
	put("name", t.Name)
	put("title", t.Title)
	put("artist", t.Artist)
	put("album", t.Album)
	put("album_artist", t.AlbumArtist)
	put("album_id", t.AlbumID)
	put("artist_id", t.ArtistID)
	put("album_dir", t.AlbumDir)
	put("track_no", t.TrackNo)
	put("disc", t.Disc)
	put("year", t.Year)
	delete(o, "disc_no") // 旧 typed 别名统一写回规范字段 disc
	put("lrc_path", t.LrcPath)
	put("lrc_name", t.LrcName)
	put("lrc_encoding", t.LrcEncoding)
	put("status", t.Status)
	if t.Duration != 0 {
		o["duration"] = t.Duration
	}
	if t.LrcLines != 0 {
		o["lrc_lines"] = t.LrcLines
	}
	if t.Instrumental {
		o["instrumental"] = true
	}
	if t.Manual {
		if _, keep := t.Extra["manual"]; !keep {
			o["manual"] = true
		}
	}
	if t.Perfect {
		o["perfect"] = true
	}
	putTrackVerifyObj(o, t.Verify)
	if len(t.Issues) > 0 {
		o["issues"] = trackIssuesToAny(t.Issues)
	}
	return o
}

func trackIssuesToAny(issues []Issue) []interface{} {
	arr := make([]interface{}, 0, len(issues))
	for _, is := range issues {
		arr = append(arr, is.Obj())
	}
	return arr
}

func IssueFromObj(o map[string]any) Issue {
	is := Issue{Extra: map[string]any{}}
	for k, v := range o {
		switch k {
		case "code":
			is.Code = core.Str(v)
		case "level":
			is.Level = core.Str(v)
		case "detail":
			is.Detail = core.Str(v)
		case "fix":
			is.Fix = core.Str(v)
		default:
			is.Extra[k] = v
		}
	}
	return is
}

func (is Issue) Obj() map[string]any {
	o := map[string]any{}
	for k, v := range is.Extra {
		o[k] = v
	}
	if is.Code != "" {
		o["code"] = is.Code
	}
	if is.Level != "" {
		o["level"] = is.Level
	}
	if is.Detail != "" {
		o["detail"] = is.Detail
	}
	if is.Fix != "" {
		o["fix"] = is.Fix
	}
	return o
}

// TracksToObj 把类型化曲目批量转回 map[string]any；只用于持久化/旧接口边界。
func TracksToObj(tracks []Track) []map[string]any {
	out := make([]map[string]any, 0, len(tracks))
	for _, t := range tracks {
		out = append(out, t.Obj())
	}
	return out
}

// TracksFromObj 把旧记录批量转成类型化曲目；未知字段进入 Extra。
func TracksFromObj(objs []map[string]any) []Track {
	out := make([]Track, 0, len(objs))
	for _, o := range objs {
		out = append(out, TrackFromObj(o))
	}
	return out
}

// SetExtra 写入未类型化字段；Extra 为 nil 时惰性初始化。
func (t *Track) SetExtra(key string, value any) {
	if t.Extra == nil {
		t.Extra = map[string]any{}
	}
	t.Extra[key] = value
}

// ObjExact 与 Obj 的区别是：类型化字段被清空时，同时删除 raw 里的旧键。
// 旧 Obj 保留 raw 是为了兼容历史调用方；typed 落库/合并必须用这个入口，
// 否则把 Manual 改回 false 时 raw 里的 true 会被重新写出去。
// readOnly=true 与 Obj(readOnly) 一样只浅层复用嵌套值，供落库编码使用。
func (t Track) ObjExact(readOnly ...bool) map[string]any {
	o := t.obj(!(len(readOnly) > 0 && readOnly[0]))
	t.exactObj(o)
	return o
}

func (t Track) exactObj(o map[string]any) {
	put := func(k string, v any) {
		if v == nil || core.Str(v) == "" {
			delete(o, k)
		}
	}
	put("id", t.ID)
	put("path", t.Path)
	put("rel", t.Rel)
	put("name", t.Name)
	put("title", t.Title)
	put("artist", t.Artist)
	put("album", t.Album)
	put("album_artist", t.AlbumArtist)
	put("album_id", t.AlbumID)
	put("artist_id", t.ArtistID)
	put("album_dir", t.AlbumDir)
	put("track_no", t.TrackNo)
	put("disc", t.Disc)
	put("year", t.Year)
	delete(o, "disc_no") // 旧 typed 别名统一写回规范字段 disc
	put("lrc_path", t.LrcPath)
	put("lrc_name", t.LrcName)
	put("lrc_encoding", t.LrcEncoding)
	put("status", t.Status)
	if t.Duration == 0 {
		delete(o, "duration")
	}
	if t.LrcLines == 0 {
		delete(o, "lrc_lines")
	}
	if !t.Instrumental {
		delete(o, "instrumental")
	}
	if !t.Manual {
		if _, keep := t.Extra["manual"]; !keep {
			delete(o, "manual")
		}
	}
	if !t.Perfect {
		delete(o, "perfect")
	}
	if t.Verify == nil {
		delete(o, "verify")
	}
	if len(t.Issues) == 0 {
		delete(o, "issues")
	}
}
