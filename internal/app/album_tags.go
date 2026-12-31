package app

// 专辑/曲目标签编辑的写入规则：算改动、校验路径、写封面缓存、写标签、回填字段。
// HTTP 只负责解析请求和响应；任务/其他入口后续可直接复用这些命令。

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/artistmeta"
	"github.com/fanyan1026/MusicLibDoc/internal/coverlib"
	"github.com/fanyan1026/MusicLibDoc/internal/intake"
	"github.com/fanyan1026/MusicLibDoc/internal/media"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/naming"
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
// 提前失败返回）后调用，不能像旧实现那样在 applyTagEdits 返回前 defer 释放。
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

func newTagEditResult(n int) TagEditResult {
	return TagEditResult{
		Recs:        make([]model.Track, 0, n),
		Bases:       make([]model.Track, 0, n),
		Failed:      []string{},
		FailedItems: []TagEditFailureItem{},
		Total:       n,
	}
}

// runTagEdits 对已选中的曲目逐首执行标签编辑。落库由调用方在拿到结果后统一做，
// 这样封面 pin 能覆盖到 SaveTracks 完成。alive 为可选的租约/取消检查回调，
// 每首写盘前检查，失效时中止循环并返回已写入与未处理数量。
func runTagEdits(targets []model.Track, req TagEditRequest, alive ...func() bool) TagEditResult {
	return applyTagEdits(targets, func(t model.Track) (model.Track, func(), *TagEditFail, bool) {
		return tagEditOne(t, req)
	}, alive...)
}

// applyTagEdits 把逐首编辑抽成可注入单条处理函数的内部实现，便于验证
// panic 路径上的 pin 清理。正常返回时 pins 转移给结果由调用方释放；中途
// panic 时由 defer 释放已收集的 pins 后继续向上抛。
func applyTagEdits(targets []model.Track, one func(model.Track) (model.Track, func(), *TagEditFail, bool), alive ...func() bool) (res TagEditResult) {
	res = newTagEditResult(len(targets))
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
	if rec.Album != t.Album {
		res.TagsChanged = true
	}
	if rec.AlbumArtistTag != t.AlbumArtistTag {
		res.TagsChanged = true
		res.ArtistChanged = true
	}
	res.Recs = append(res.Recs, rec)
	res.Bases = append(res.Bases, t)
	res.Changed++
}

func (res *TagEditResult) Fail(t model.Track, f *TagEditFail) {
	appendTagFail(&res.Failed, &res.FailedItems, t, f)
}

func appendTagFail(failed *[]string, items *[]TagEditFailureItem, t model.Track, f *TagEditFail) {
	name := t.Name
	p := f.Params
	if p.Name == "" {
		p.Name = name
	}
	*failed = append(*failed, name+"："+f.Msg)
	*items = append(*items, TagEditFailureItem{
		ErrorCode: f.Code, Params: p, Error: name + "：" + f.Msg,
	})
}

// tagWriteTarget 校验曲目可写并返回音频路径。
func tagWriteTarget(t model.Track) (string, *TagEditFail) {
	if !t.TagWritable {
		return "", &TagEditFail{Code: "tags_unsupported_format", Msg: "该格式不支持写标签"}
	}
	path := t.Path
	if path == "" {
		return "", &TagEditFail{Code: "path_empty", Msg: "路径为空"}
	}
	policy := store.LoadRootPolicy()
	if !policy.CheckLoose(path).Allow {
		return "", &TagEditFail{Code: "path_outside_library", Msg: "曲目路径不在音乐目录内"}
	}
	return path, nil
}

// tagWriteTags 写文本标签与内嵌封面（media 层做 staging + 校验 + rename）。
func tagWriteTags(path string, updates map[string]string, cover []byte) *TagEditFail {
	if err := media.WriteAudioTagsWithCover(path, updates, cover, nil, false); err != nil {
		return &TagEditFail{Code: "tag_write_failed", Msg: "写标签失败 " + err.Error(), Params: tagDetail(err)}
	}
	touchIntakeDst(path)
	return nil
}

// touchIntakeDst 在标签/封面写盘成功后刷新入库账本的目标指纹；失败只记日志，
// 不影响已经成功的写盘，撤销时用户仍可按旧指纹确认差异。
func touchIntakeDst(path string) {
	led, err := intake.Default()
	if err != nil {
		return
	}
	if _, err := led.TouchDstFile(path); err != nil {
		store.Logf("WARN", "Failed to update intake destination fingerprint: "+err.Error())
	}
}

// tagEditOne 处理单首曲目：算改动 → 校验可写 → 写封面缓存 → 写标签 → 回填字段。
func tagEditOne(t model.Track, req TagEditRequest) (rec model.Track, pin func(), fail *TagEditFail, skipped bool) {
	updates := tagEditUpdates(t, req)
	if len(updates) == 0 && !req.CoverIntent {
		return model.Track{}, nil, nil, true
	}
	path, fail := tagWriteTarget(t)
	if fail != nil {
		return model.Track{}, nil, fail, false
	}
	if req.DryRun {
		// 预检不写文件，但返回原记录而不是零值 Track：CollectOne 会用它计算
		// TagsChanged/ArtistChanged 并追加到 Recs，零值记录会污染结果语义。
		return t, nil, nil, false
	}
	rec = t.Clone()
	if len(req.Cover) > 0 {
		var coverFail *TagEditFail
		rec, pin, coverFail = tagEditWriteCover(rec, path, req.Cover)
		if coverFail != nil {
			return rec, pin, coverFail, false
		}
	}
	if fail := tagWriteTags(path, updates, req.Cover); fail != nil {
		if pin != nil {
			pin()
		}
		return model.Track{}, nil, fail, false
	}
	rec = applyTagEditFields(rec, updates)
	return rec, pin, nil, false
}

func tagEditUpdates(t model.Track, req TagEditRequest) map[string]string {
	updates := map[string]string{}
	if req.AlbumName != "" && t.Album != req.AlbumName {
		updates["album"] = req.AlbumName
	}
	if req.AlbumArtist != "" && t.AlbumArtistTag != req.AlbumArtist {
		updates["album_artist"] = req.AlbumArtist
	}
	if req.Artist != "" && t.Artist != req.Artist {
		updates["artist"] = req.Artist
	}
	title, track := req.Title, req.Track
	if ov, ok := req.PerTrack[t.ID]; ok {
		if ov.Title != "" {
			title = ov.Title
		}
		if ov.Track != "" {
			track = ov.Track
		}
	}
	if title != "" && t.Title != title {
		updates["title"] = title
	}
	if track != "" && !sameTrackNo(t.TrackNo, track) {
		updates["track"] = track
	}
	return updates
}

func sameTrackNo(a, b string) bool {
	a, b = strings.TrimSpace(a), strings.TrimSpace(b)
	if a == b {
		return true
	}
	ai, aerr := strconv.Atoi(a)
	bi, berr := strconv.Atoi(b)
	return aerr == nil && berr == nil && ai == bi
}

func tagEditWriteCover(rec model.Track, path string, cover []byte) (model.Track, func(), *TagEditFail) {
	rec.ClearCoverRef()
	coverPath, coverBytes := coverlib.PickEmbeddedCover(path, cover)
	if coverPath == "" {
		return rec, nil, nil
	}
	if len(coverBytes) > 0 {
		if werr := media.WriteCoverFileAtomic(coverPath, coverBytes); werr != nil {
			return rec, nil, &TagEditFail{Code: "cover_cache_write_failed", Msg: "封面缓存写入失败 " + werr.Error(),
				Params: TagEditFailParams{Detail: werr.Error(), DetailCode: "cover_cache_write_io"}}
		}
	}
	unpin := media.PinCoverPath(coverPath)
	if unpin == nil {
		return rec, nil, &TagEditFail{Code: "cover_cache_missing", Msg: "封面缓存文件已丢失，请重试"}
	}
	rec.SetCoverRef(coverPath, coverlib.CoverHashOfPath(coverPath))
	return rec, unpin, nil
}

func applyTagEditFields(rec model.Track, updates map[string]string) model.Track {
	if v, ok := updates["album"]; ok {
		rec.Album = v
		albumName := naming.AlbumDisplayName(v, rec.DirAlbum)
		rec.AlbumName = albumName
		rec.AlbumDisplay = albumName
		rec.SetIsSingle(false)
	}
	if v, ok := updates["album_artist"]; ok {
		rec.AlbumArtistTag = v
		rec.AlbumArtist = artistmeta.MainOf(v)
	}
	if v, ok := updates["title"]; ok {
		rec.Title = v
	}
	if v, ok := updates["artist"]; ok {
		rec.Artist = v
		rec.ArtistMain = artistmeta.MainOf(v)
		rec.ArtistFeat = artistmeta.FeatOf(v)
	}
	if v, ok := updates["track"]; ok {
		rec.TrackNo = naming.NormTrackNo(v)
	}
	return rec
}

// TagDetail 把 tagio 的行为契约错误翻译成 detail_code + 字段参数。
func (s *TracksService) TagDetail(err error) TagEditFailParams { return tagDetail(err) }

func tagDetail(err error) TagEditFailParams {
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
