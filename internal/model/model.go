// Package model 是跨模块共享的类型化实体。
// 领域内部新代码优先用这里的 struct；旧记录 map 的读写转换统一收口在 codec.go。
package model

import "github.com/fanyan1026/MusicLibDoc/internal/core"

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

// NoteParams 把问题记录转成任务摘要/事件使用的参数对象；未知字段随 Extra 保留。
func (is Issue) NoteParams() NoteParams {
	return is.obj()
}

// Meta 提取 core 歌词格式化与匹配评分算法需要的最小曲目元数据，
// 避免为了调用纯算法把整个 Track 转回 raw map。
func (t Track) Meta() core.TrackMeta {
	return core.TrackMeta{
		Name:     t.Name,
		Title:    t.Title,
		Artist:   t.Artist,
		Album:    t.Album,
		Duration: t.Duration,
	}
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

// SetExtra 写入未类型化字段；Extra 为 nil 时惰性初始化。
func (t *Track) SetExtra(key string, value any) {
	if t.Extra == nil {
		t.Extra = map[string]any{}
	}
	t.Extra[key] = value
}

// DeleteExtra 删除未类型化字段，同时清掉首次转换时保留的 raw 旧键，
// 避免 Obj() 把已撤销的标记或备注又从 raw 里带出来。
func (t *Track) DeleteExtra(key string) {
	delete(t.Extra, key)
	if t.raw != nil {
		delete(t.raw, key)
	}
}

// Clone 深拷贝问题记录及其扩展字段，调用方修改副本不会污染曲库中的共享 issue。
func (is Issue) Clone() Issue {
	c := is
	if is.Extra != nil {
		c.Extra = CloneValue(is.Extra).(map[string]any)
	}
	return c
}
