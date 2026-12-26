package app

// 专辑/曲目标签编辑的写入规则：算改动、校验路径、写封面缓存、写标签、回填字段。
// HTTP 只负责解析请求和响应；任务/其他入口后续可直接复用这些命令。

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/media"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
	"github.com/fanyan1026/MusicLibDoc/internal/tagio"
)

type TagTrackEdit struct {
	Title string
	Track string
}

type TagEditRequest struct {
	Dir         string
	AlbumName   string
	AlbumArtist string
	Artist      string
	Title       string
	Track       string
	PerTrack    map[string]TagTrackEdit
	Cover       []byte
	CoverIntent bool
	DryRun      bool
	IDSet       map[string]bool
}

// TagEditFailParams 是标签编辑失败时给前端本地化的参数集合。
type TagEditFailParams struct {
	Name       string `json:"name,omitempty"`
	Detail     string `json:"detail,omitempty"`
	DetailCode string `json:"detail_code,omitempty"`
	Format     string `json:"format,omitempty"`
	Field      string `json:"field,omitempty"`
	Max        int    `json:"max,omitempty"`
}

type TagEditFail struct {
	Code   string
	Msg    string
	Params TagEditFailParams
	Status int
}

// TagEditFailureItem 是批量标签编辑的失败明细。
type TagEditFailureItem struct {
	ErrorCode string            `json:"error_code"`
	Params    TagEditFailParams `json:"params"`
	Error     string            `json:"error"`
}

type TagEditResult struct {
	Recs          []model.Track
	Bases         []model.Track
	Failed        []string
	FailedItems   []TagEditFailureItem
	Changed       int
	Total         int
	TagsChanged   bool
	ArtistChanged bool
	// Canceled 表示租约/写入许可在逐首写盘前失效，循环提前中止。
	Canceled bool
	Skipped  int
	pins     TagPins
}

// ReleasePins 释放编辑期间持有的路径 pin；调用方只在 SaveTracks 完成（或
// 提前失败返回）后调用，不能像旧实现那样在 ApplyTagEdits 返回前 defer 释放。
func (res *TagEditResult) ReleasePins() {
	if res == nil {
		return
	}
	res.pins.Release()
	res.pins = nil
}

type TagPins []func()

func (p *TagPins) Add(pin func()) {
	if pin != nil {
		*p = append(*p, pin)
	}
}

func (p TagPins) Release() {
	for _, unpin := range p {
		unpin()
	}
}

func NewTagEditResult(n int) TagEditResult {
	return TagEditResult{
		Recs:        make([]model.Track, 0, n),
		Bases:       make([]model.Track, 0, n),
		Failed:      []string{},
		FailedItems: []TagEditFailureItem{},
		Total:       n,
	}
}

// ApplyTagEdits 对已选中的曲目逐首执行标签编辑。落库由调用方在拿到结果后统一做，
// 这样封面 pin 能覆盖到 SaveTracks 完成。alive 为可选的租约/取消检查回调，
// 每首写盘前检查，失效时中止循环并返回已写入与未处理数量。
func ApplyTagEdits(targets []model.Track, req TagEditRequest, alive ...func() bool) TagEditResult {
	return applyTagEdits(targets, func(t model.Track) (model.Track, func(), *TagEditFail, bool) {
		return TagEditOne(t, req)
	}, alive...)
}

// applyTagEdits 把逐首编辑抽成可注入单条处理函数的内部实现，便于验证
// panic 路径上的 pin 清理。正常返回时 pins 转移给结果由调用方释放；中途
// panic 时由 defer 释放已收集的 pins 后继续向上抛。
func applyTagEdits(targets []model.Track, one func(model.Track) (model.Track, func(), *TagEditFail, bool), alive ...func() bool) (res TagEditResult) {
	res = NewTagEditResult(len(targets))
	isAlive := func() bool { return len(alive) == 0 || alive[0] == nil || alive[0]() }
	completed := false
	defer func() {
		if !completed {
			res.ReleasePins()
		}
	}()
	for i, t := range targets {
		if !isAlive() {
			res.Canceled = true
			res.Skipped = len(targets) - i
			break
		}
		rec, pin, fail, skipped := one(t)
		res.CollectOne(t, rec, pin, fail, skipped, &res.pins)
	}
	completed = true
	return res
}

func (res *TagEditResult) CollectOne(t, rec model.Track, pin func(), fail *TagEditFail, skipped bool, pins *TagPins) {
	pins.Add(pin)
	if fail != nil {
		res.Fail(t, fail)
		return
	}
	if skipped {
		return
	}
	tr, rr := t.Obj(), rec.Obj()
	if core.Str(rr["album"]) != core.Str(tr["album"]) {
		res.TagsChanged = true
	}
	if core.Str(rr["album_artist_tag"]) != core.Str(tr["album_artist_tag"]) {
		res.TagsChanged = true
		res.ArtistChanged = true
	}
	res.Recs = append(res.Recs, rec)
	res.Bases = append(res.Bases, t)
	res.Changed++
}

func (res *TagEditResult) Fail(t model.Track, f *TagEditFail) {
	AppendTagFail(&res.Failed, &res.FailedItems, t, f)
}

func AppendTagFail(failed *[]string, items *[]TagEditFailureItem, t model.Track, f *TagEditFail) {
	name := core.Str(t.Obj()["name"])
	p := f.Params
	if p.Name == "" {
		p.Name = name
	}
	*failed = append(*failed, name+"："+f.Msg)
	*items = append(*items, TagEditFailureItem{
		ErrorCode: f.Code, Params: p, Error: name + "：" + f.Msg,
	})
}

// TagWriteTarget 校验曲目可写并返回音频路径。
func TagWriteTarget(t model.Track) (string, *TagEditFail) {
	raw := t.Obj()
	if b, _ := raw["tag_writable"].(bool); !b {
		return "", &TagEditFail{Code: "tags_unsupported_format", Msg: "该格式不支持写标签"}
	}
	path := core.Str(raw["path"])
	if path == "" {
		return "", &TagEditFail{Code: "path_empty", Msg: "路径为空"}
	}
	dirs := core.ParseStringList(store.LoadConfig()["music_dirs"])
	if !store.SafeInsideLoose(path, dirs) {
		return "", &TagEditFail{Code: "path_outside_library", Msg: "曲目路径不在音乐目录内"}
	}
	return path, nil
}

// TagWriteTags 写文本标签与内嵌封面（media 层做 staging + 校验 + rename）。
func TagWriteTags(path string, updates map[string]string, cover []byte) *TagEditFail {
	if err := media.WriteAudioTagsWithCover(path, updates, cover, nil, false); err != nil {
		return &TagEditFail{Code: "tag_write_failed", Msg: "写标签失败 " + err.Error(), Params: TagDetail(err)}
	}
	return nil
}

// TagEditOne 处理单首曲目：算改动 → 校验可写 → 写封面缓存 → 写标签 → 回填字段。
func TagEditOne(t model.Track, req TagEditRequest) (rec model.Track, pin func(), fail *TagEditFail, skipped bool) {
	updates := TagEditUpdates(t, req)
	if len(updates) == 0 && !req.CoverIntent {
		return model.Track{}, nil, nil, true
	}
	path, fail := TagWriteTarget(t)
	if fail != nil {
		return model.Track{}, nil, fail, false
	}
	if req.DryRun {
		// 预检不写文件，但返回原记录而不是零值 Track：CollectOne 会用它计算
		// TagsChanged/ArtistChanged 并追加到 Recs，零值记录会污染结果语义。
		return t, nil, nil, false
	}
	rec = model.TrackFromObj(core.CopyObj(t.Obj()))
	if len(req.Cover) > 0 {
		var coverFail *TagEditFail
		rec, pin, coverFail = TagEditWriteCover(rec, path, req.Cover)
		if coverFail != nil {
			return rec, pin, coverFail, false
		}
	}
	if fail := TagWriteTags(path, updates, req.Cover); fail != nil {
		if pin != nil {
			pin()
		}
		return model.Track{}, nil, fail, false
	}
	rec = ApplyTagEditFields(rec, updates)
	return rec, pin, nil, false
}

func TagEditUpdates(t model.Track, req TagEditRequest) map[string]string {
	raw := t.Obj()
	updates := map[string]string{}
	if req.AlbumName != "" && core.Str(raw["album"]) != req.AlbumName {
		updates["album"] = req.AlbumName
	}
	if req.AlbumArtist != "" && core.Str(raw["album_artist_tag"]) != req.AlbumArtist {
		updates["album_artist"] = req.AlbumArtist
	}
	if req.Artist != "" && core.Str(raw["artist"]) != req.Artist {
		updates["artist"] = req.Artist
	}
	title, track := req.Title, req.Track
	if ov, ok := req.PerTrack[core.Str(raw["id"])]; ok {
		if ov.Title != "" {
			title = ov.Title
		}
		if ov.Track != "" {
			track = ov.Track
		}
	}
	if title != "" && core.Str(raw["title"]) != title {
		updates["title"] = title
	}
	if track != "" && !SameTrackNo(core.Str(raw["track_no"]), track) {
		updates["track"] = track
	}
	return updates
}

func SameTrackNo(a, b string) bool {
	a, b = strings.TrimSpace(a), strings.TrimSpace(b)
	if a == b {
		return true
	}
	ai, aerr := strconv.Atoi(a)
	bi, berr := strconv.Atoi(b)
	return aerr == nil && berr == nil && ai == bi
}

func TagEditWriteCover(rec model.Track, path string, cover []byte) (model.Track, func(), *TagEditFail) {
	raw := rec.Obj()
	delete(raw, "cover_embedded_path")
	delete(raw, "cover_hash")
	delete(raw, "cover_embedded")
	coverPath, coverBytes := scan.PickEmbeddedCover(path, cover)
	if coverPath == "" {
		return model.TrackFromObj(raw), nil, nil
	}
	if len(coverBytes) > 0 {
		if werr := media.WriteCoverFileAtomic(coverPath, coverBytes); werr != nil {
			return model.TrackFromObj(raw), nil, &TagEditFail{Code: "cover_cache_write_failed", Msg: "封面缓存写入失败 " + werr.Error(),
				Params: TagEditFailParams{Detail: werr.Error(), DetailCode: "cover_cache_write_io"}}
		}
	}
	unpin := media.PinCoverPath(coverPath)
	if unpin == nil {
		return model.TrackFromObj(raw), nil, &TagEditFail{Code: "cover_cache_missing", Msg: "封面缓存文件已丢失，请重试"}
	}
	raw["cover_embedded_path"] = coverPath
	raw["cover_hash"] = scan.CoverHashOfPath(coverPath)
	return model.TrackFromObj(raw), unpin, nil
}

func ApplyTagEditFields(rec model.Track, updates map[string]string) model.Track {
	raw := rec.Obj()
	if v, ok := updates["album"]; ok {
		raw["album"] = v
		raw["album_name"] = scan.AlbumDisplayName(v, core.Str(raw["dir_album"]))
		raw["album_display"] = raw["album_name"]
		raw["is_single"] = false
	}
	if v, ok := updates["album_artist"]; ok {
		raw["album_artist_tag"] = v
		raw["album_artist"] = scan.ArtistMainOf(v)
	}
	if v, ok := updates["title"]; ok {
		raw["title"] = v
	}
	if v, ok := updates["artist"]; ok {
		raw["artist"] = v
		raw["artist_main"] = scan.ArtistMainOf(v)
		raw["artist_feat"] = core.ToAnySlice(scan.ArtistFeatOf(v))
	}
	if v, ok := updates["track"]; ok {
		raw["track_no"] = v
	}
	return model.TrackFromObj(raw)
}

// TagDetail 把 tagio 的行为契约错误翻译成 detail_code + 字段参数。
func TagDetail(err error) TagEditFailParams {
	p := TagEditFailParams{Detail: err.Error(), DetailCode: "tagio_error"}
	if te := tagio.AsError(err); te != nil {
		p.DetailCode = "tagio_" + string(te.Kind)
		if te.Format != "" {
			p.Format = te.Format
		}
		if te.Field != "" {
			p.Field = te.Field
		}
	}
	return p
}

func tagParamsJSON(p TagEditFailParams) json.RawMessage {
	if p == (TagEditFailParams{}) {
		return nil
	}
	raw, err := json.Marshal(p)
	if err != nil {
		return nil
	}
	return raw
}
