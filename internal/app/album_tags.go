package app

// 专辑/曲目标签编辑的写入规则：算改动、校验路径、写封面缓存、写标签、回填字段。
// HTTP 只负责解析请求和响应；任务/其他入口后续可直接复用这些命令。

import (
	"strconv"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/media"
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

type TagEditFail struct {
	Code   string
	Msg    string
	Params core.Obj
	Status int
}

type TagEditResult struct {
	Recs          []core.Obj
	Bases         []core.Obj
	Failed        []string
	FailedItems   []core.Obj
	Changed       int
	Total         int
	TagsChanged   bool
	ArtistChanged bool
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
		Recs:        make([]core.Obj, 0, n),
		Bases:       make([]core.Obj, 0, n),
		Failed:      []string{},
		FailedItems: []core.Obj{},
		Total:       n,
	}
}

// ApplyTagEdits 对已选中的曲目逐首执行标签编辑。落库由调用方在拿到结果后统一做，
// 这样封面 pin 能覆盖到 SaveBatch 完成。
func ApplyTagEdits(targets []core.Obj, req TagEditRequest) TagEditResult {
	res := NewTagEditResult(len(targets))
	var pins TagPins
	defer pins.Release()
	for _, t := range targets {
		rec, pin, fail, skipped := TagEditOne(t, req)
		res.CollectOne(t, rec, pin, fail, skipped, &pins)
	}
	return res
}

func (res *TagEditResult) CollectOne(t, rec core.Obj, pin func(), fail *TagEditFail, skipped bool, pins *TagPins) {
	pins.Add(pin)
	if fail != nil {
		res.Fail(t, fail)
		return
	}
	if skipped {
		return
	}
	if core.Str(rec["album"]) != core.Str(t["album"]) {
		res.TagsChanged = true
	}
	if core.Str(rec["album_artist_tag"]) != core.Str(t["album_artist_tag"]) {
		res.TagsChanged = true
		res.ArtistChanged = true
	}
	res.Recs = append(res.Recs, rec)
	res.Bases = append(res.Bases, t)
	res.Changed++
}

func (res *TagEditResult) Fail(t core.Obj, f *TagEditFail) {
	AppendTagFail(&res.Failed, &res.FailedItems, t, f)
}

func AppendTagFail(failed *[]string, items *[]core.Obj, t core.Obj, f *TagEditFail) {
	name := core.Str(t["name"])
	p := core.Obj{"name": name}
	for k, v := range f.Params {
		p[k] = v
	}
	*failed = append(*failed, name+"："+f.Msg)
	*items = append(*items, core.Obj{
		"error_code": f.Code, "params": p, "error": name + "：" + f.Msg,
	})
}

// TagWriteTarget 校验曲目可写并返回音频路径。
func TagWriteTarget(t core.Obj) (string, *TagEditFail) {
	if b, _ := t["tag_writable"].(bool); !b {
		return "", &TagEditFail{Code: "tags_unsupported_format", Msg: "该格式不支持写标签"}
	}
	path := core.Str(t["path"])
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
		return &TagEditFail{Code: "tag_write_failed", Msg: "写标签失败 " + err.Error(), Params: tagDetail(err)}
	}
	return nil
}

// TagEditOne 处理单首曲目：算改动 → 校验可写 → 写封面缓存 → 写标签 → 回填字段。
func TagEditOne(t core.Obj, req TagEditRequest) (rec core.Obj, pin func(), fail *TagEditFail, skipped bool) {
	updates := TagEditUpdates(t, req)
	if len(updates) == 0 && !req.CoverIntent {
		return nil, nil, nil, true
	}
	path, fail := TagWriteTarget(t)
	if fail != nil {
		return nil, nil, fail, false
	}
	if req.DryRun {
		return nil, nil, nil, false
	}
	rec = core.CopyObj(t)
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
		return nil, nil, fail, false
	}
	ApplyTagEditFields(rec, updates)
	return rec, pin, nil, false
}

func TagEditUpdates(t core.Obj, req TagEditRequest) map[string]string {
	updates := map[string]string{}
	if req.AlbumName != "" && core.Str(t["album"]) != req.AlbumName {
		updates["album"] = req.AlbumName
	}
	if req.AlbumArtist != "" && core.Str(t["album_artist_tag"]) != req.AlbumArtist {
		updates["album_artist"] = req.AlbumArtist
	}
	if req.Artist != "" && core.Str(t["artist"]) != req.Artist {
		updates["artist"] = req.Artist
	}
	title, track := req.Title, req.Track
	if ov, ok := req.PerTrack[core.Str(t["id"])]; ok {
		if ov.Title != "" {
			title = ov.Title
		}
		if ov.Track != "" {
			track = ov.Track
		}
	}
	if title != "" && core.Str(t["title"]) != title {
		updates["title"] = title
	}
	if track != "" && !SameTrackNo(core.Str(t["track_no"]), track) {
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

func TagEditWriteCover(rec core.Obj, path string, cover []byte) (core.Obj, func(), *TagEditFail) {
	delete(rec, "cover_embedded_path")
	delete(rec, "cover_hash")
	delete(rec, "cover_embedded")
	coverPath, coverBytes := scan.PickEmbeddedCover(path, cover)
	if coverPath == "" {
		return rec, nil, nil
	}
	if len(coverBytes) > 0 {
		if werr := media.WriteCoverFileAtomic(coverPath, coverBytes); werr != nil {
			return rec, nil, &TagEditFail{Code: "cover_cache_write_failed", Msg: "封面缓存写入失败 " + werr.Error(),
				Params: core.Obj{"detail": werr.Error(), "detail_code": "cover_cache_write_io"}}
		}
	}
	unpin := media.PinCoverPath(coverPath)
	if unpin == nil {
		return rec, nil, &TagEditFail{Code: "cover_cache_missing", Msg: "封面缓存文件已丢失，请重试"}
	}
	rec["cover_embedded_path"] = coverPath
	rec["cover_hash"] = scan.CoverHashOfPath(coverPath)
	return rec, unpin, nil
}

func ApplyTagEditFields(rec core.Obj, updates map[string]string) {
	if v, ok := updates["album"]; ok {
		rec["album"] = v
		rec["album_name"] = scan.AlbumDisplayName(v, core.Str(rec["dir_album"]))
		rec["album_display"] = rec["album_name"]
		rec["is_single"] = false
	}
	if v, ok := updates["album_artist"]; ok {
		rec["album_artist_tag"] = v
		rec["album_artist"] = scan.ArtistMainOf(v)
	}
	if v, ok := updates["title"]; ok {
		rec["title"] = v
	}
	if v, ok := updates["artist"]; ok {
		rec["artist"] = v
		rec["artist_main"] = scan.ArtistMainOf(v)
		rec["artist_feat"] = core.ToAnySlice(scan.ArtistFeatOf(v))
	}
	if v, ok := updates["track"]; ok {
		rec["track_no"] = v
	}
}

// tagDetail 把 tagio 的行为契约错误翻译成 detail_code + 字段参数。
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
