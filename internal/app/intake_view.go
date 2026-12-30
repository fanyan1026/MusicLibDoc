package app

// 最近入库读模型：查询账本、按库里当前状态组装条目，并由纯投影函数完成访客脱敏。
// HTTP 只负责解析查询参数、判定访客身份与错误响应映射。

import (
	"github.com/fanyan1026/MusicLibDoc/internal/readmodel"
	"os"
	"path/filepath"

	"github.com/fanyan1026/MusicLibDoc/internal/intake"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// IntakeListQuery 是最近入库的查询条件。
type IntakeListQuery struct {
	Limit, Offset  int
	Scope          string
	Source, Status string
}

// IntakeItemView 是最近入库列表的单条记录；可空字段用指针保留「字段存在但值为空」的旧协议。
type IntakeItemView struct {
	ID             string                         `json:"id"`
	At             int64                          `json:"at"`
	Source         string                         `json:"source"`
	Src            string                         `json:"src"`
	Dst            string                         `json:"dst"`
	Size           int64                          `json:"size"`
	SizeUnknown    bool                           `json:"size_unknown,omitempty"`
	Path           string                         `json:"path"`
	Status         string                         `json:"status"`
	Note           string                         `json:"note"`
	Review         string                         `json:"review"`
	JobID          string                         `json:"job_id"`
	AlbumKey       string                         `json:"album_key"`
	NoteParts      []readmodel.IntakeNotePartView `json:"note_parts,omitempty"`
	AlbumCount     *int                           `json:"album_count,omitempty"`
	Sidecars       []string                       `json:"sidecars,omitempty"`
	FileMissing    bool                           `json:"file_missing,omitempty"`
	InLibrary      bool                           `json:"in_library,omitempty"`
	PathLocked     bool                           `json:"path_locked,omitempty"`
	TrackStatus    *string                        `json:"track_status,omitempty"`
	Lrc            *bool                          `json:"lrc,omitempty"`
	AutoAt         *float64                       `json:"auto_at,omitempty"`
	AutoTry        *float64                       `json:"auto_try,omitempty"`
	Issues         *any                           `json:"issues,omitempty"`
	Album          *string                        `json:"album,omitempty"`
	Title          *string                        `json:"title,omitempty"`
	TagTitle       *string                        `json:"tag_title,omitempty"`
	TagArtist      *string                        `json:"tag_artist,omitempty"`
	TagAlbum       *string                        `json:"tag_album,omitempty"`
	AlbumArtistTag *string                        `json:"album_artist_tag,omitempty"`
	Artist         *string                        `json:"artist,omitempty"`
	TrackNo        *string                        `json:"track_no,omitempty"`
	Disc           *string                        `json:"disc,omitempty"`
}

// IntakeRecentView 是最近入库列表响应。
type IntakeRecentView struct {
	Items     []IntakeItemView `json:"items"`
	Queue     int              `json:"queue"`
	Confirmed int              `json:"confirmed"`
	Total     int              `json:"total"`
	Truncated bool             `json:"truncated"`
	Offset    int              `json:"offset"`
	HasMore   bool             `json:"has_more"`
}

func intakeStrPtr(s string) *string   { return &s }
func intakeBoolPtr(b bool) *bool      { return &b }
func intakeNumPtr(n float64) *float64 { return &n }

// AlbumKey 与前端「同目录即同一张专辑」的判定保持一致。
func (s *IntakeService) AlbumKey(p string) string { return intakeAlbumKey(p) }

func intakeAlbumKey(p string) string {
	return filepath.ToSlash(filepath.Dir(p))
}

// Page 按 offset/limit 切页；limit=0 表示从 offset 起全部。
func (s *IntakeService) Page(all []intake.Entry, offset, limit int) ([]intake.Entry, bool) {
	return intakePage(all, offset, limit)
}

func intakePage(all []intake.Entry, offset, limit int) ([]intake.Entry, bool) {
	if offset > len(all) {
		offset = len(all)
	}
	if len(all) == 0 || offset == len(all) {
		return []intake.Entry{}, false
	}
	end := len(all)
	if limit > 0 && offset+limit < end {
		end = offset + limit
	}
	return all[offset:end], end < len(all)
}

// Recent 返回最近的入库记录，并附上曲库里的当前状态。
func (s *IntakeService) Recent(q IntakeListQuery, viewer bool) (*IntakeRecentView, error) {
	led, err := intake.Default()
	if err != nil {
		return nil, err
	}
	entries, total, albumCounts, hasMore := intakeSelect(led, q)
	tracks := intakeTracksByPath()
	items := make([]IntakeItemView, 0, len(entries))
	for _, e := range entries {
		items = append(items, buildIntakeItem(e, albumCounts, tracks, viewer))
	}
	return &IntakeRecentView{
		Items: items, Queue: len(led.Queue(0)),
		Confirmed: len(led.Confirmed(0)), Total: total, Truncated: hasMore,
		Offset: q.Offset, HasMore: hasMore,
	}, nil
}

// intakeSelect 按 scope 取全集、算每张专辑的条数，再切页。
func intakeSelect(led *intake.Ledger, q IntakeListQuery) ([]intake.Entry, int, map[string]int, bool) {
	var all []intake.Entry
	switch q.Scope {
	case "queue", "pending":
		// 前端把待确认视图叫 pending，旧调用叫 queue：两者都是「已入账、未人工确认」的队列。
		all = led.Queue(0)
	case "confirmed":
		all = led.Confirmed(0)
	default:
		// 不带 scope 的老接口也按完整集合算 total；limit 只控制返回条数。
		all = led.List(0, q.Source, q.Status)
	}
	counts := map[string]int{}
	for _, e := range all {
		counts[intakeAlbumKey(e.Dst)]++
	}
	entries, hasMore := intakePage(all, q.Offset, q.Limit)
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

// BuildItem 把一条账本记录转成前端条目，命中曲库时再补曲目状态。
func (s *IntakeService) BuildItem(e intake.Entry, albumCounts map[string]int, tracks map[string]model.Track, viewer bool) IntakeItemView {
	return buildIntakeItem(e, albumCounts, tracks, viewer)
}

func buildIntakeItem(e intake.Entry, albumCounts map[string]int, tracks map[string]model.Track, viewer bool) IntakeItemView {
	// 备注文本与结构化参数里可能嵌着 src/dst 绝对路径：连同顶层路径字段一起，
	// 对只读访客脱敏，避免访客从备注反推出音乐库/待整理目录的绝对路径。
	hints := append([]string{e.Src, e.Dst}, e.Sidecars...)
	o := IntakeItemView{
		ID: e.ID, At: e.At, Source: e.Source,
		Src: readmodel.ViewerPath(viewer, e.Src), Dst: readmodel.ViewerPath(viewer, e.Dst),
		// Size=-1 是「未知大小」的旧账本哨兵，不能当字节数暴露给导出/前端。
		Size: max(e.Size, 0), SizeUnknown: e.Size < 0,
		// path 是前端「改标签 / 改路径」用的当前文件路径。接口早期只给 dst，
		// 工作台按 path 禁用按钮，导致最近入库的「改标签」永远点不动。
		Path:   readmodel.ViewerPath(viewer, e.Dst),
		Status: e.Status, Note: readmodel.MaskViewerNoteText(viewer, e.Note, hints...), Review: e.Review,
		JobID: e.JobID,
		// 崩溃恢复待核对项不能确认目标文件归属：前端隐藏改标签/改路径/撤销，
		// 只保留确认与忽略；后端入口也会再次拒绝。
		PathLocked: !intake.IsPathActionable(e),
	}
	if len(e.NoteParts) > 0 {
		o.NoteParts = readmodel.MaskViewerNoteParts(viewer, e.NoteParts, hints...)
	}
	key := intakeAlbumKey(e.Dst)
	// album_key 用来把同一专辑目录的条目归到一起。管理员仍拿完整路径兼容旧前端；
	// 只读访客只能拿到按目录派生的稳定哈希，避免从最近入库列表推出音乐库绝对路径。
	o.AlbumKey = readmodel.ViewerAlbumKey(viewer, key)
	if n := albumCounts[key]; n > 0 {
		o.AlbumCount = &n
	}
	if len(e.Sidecars) > 0 {
		// 只报文件名：完整路径对用户没意义，还占屏幕。
		names := make([]string, 0, len(e.Sidecars))
		for _, sc := range e.Sidecars {
			names = append(names, readmodel.PathBaseName(sc))
		}
		o.Sidecars = names
	}
	if t, ok := tracks[e.Dst]; ok {
		// 库里记录还在但文件已经被撤走/手删：索引是旧的，不能报成“已入库”。
		if _, err := os.Stat(e.Dst); err == nil {
			intakeLibFields(viewer, &o, t)
		} else {
			o.FileMissing = true
		}
	}
	return o
}

// intakeLibFields 回填曲库现值：状态、歌词、自动处理次数与标签现值。
func intakeLibFields(viewer bool, o *IntakeItemView, t model.Track) {
	o.InLibrary = true
	o.TrackStatus = intakeStrPtr(t.Status)
	o.Lrc = intakeBoolPtr(t.LrcPath != "" || t.InlineKey != "")
	o.AutoAt = intakeNumPtr(float64(t.AutoAt))
	o.AutoTry = intakeNumPtr(float64(t.AutoTry))
	var issues any
	if t.Issues != nil {
		issues = t.Issues
	}
	if viewer {
		// TrackForViewer 会递归脱敏 issues[].extra；不能直接把曲库原始 issues
		// 交给访客，否则 target_lrc/backup 里的绝对路径会从最近入库接口漏出。
		issues = readmodel.TrackForViewer(t).Issues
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
