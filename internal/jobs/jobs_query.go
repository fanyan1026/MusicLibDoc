package jobs

import (
	"fmt"
	"os"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/fix"
	"github.com/fanyan1026/MusicLibDoc/internal/library"
	"github.com/fanyan1026/MusicLibDoc/internal/match"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// noteRow 读取摘要或事件里的对象行，兼容当前类型化参数与历史 JSON 解出的普通 map。
func noteRow(v any) (model.NoteParams, bool) {
	switch row := v.(type) {
	case model.NoteParams:
		return row, true
	case map[string]any:
		return model.NoteParams(row), true
	}
	return nil, false
}

// jobDoneItem 是下载/修复/无损任务里成功项的统一结果行；只在写 summary
// 与事件流时转回旧 NoteParams 协议，字段名保持 id/name/action/details。
type jobDoneItem struct {
	ID      string
	Name    string
	Action  string
	Details string
}

func (r jobDoneItem) toParams() model.NoteParams {
	p := model.NoteParams{"id": r.ID, "name": r.Name, "details": r.Details}
	if r.Action != "" {
		p["action"] = r.Action
	}
	return p
}

// downloadDoneItem 是歌词下载成功行，保留旧协议的来源、评分、行数和路径。
type downloadDoneItem struct {
	ID     string
	Name   string
	Source string
	Score  float64
	Lines  int
	Path   string
}

func (r downloadDoneItem) toParams() model.NoteParams {
	return model.NoteParams{
		"id": r.ID, "name": r.Name, "source": r.Source,
		"score": r.Score, "lines": r.Lines, "path": r.Path,
	}
}

// jobIssueItem 是跳过/失败结果行；name/action/reason_params 按需出现。
type jobIssueItem struct {
	ID           string
	Name         string
	Action       string
	Reason       string
	ReasonCode   string
	ReasonParams model.NoteParams
}

func (r jobIssueItem) toParams() model.NoteParams {
	p := model.NoteParams{"id": r.ID, "reason": r.Reason, "reason_code": r.ReasonCode}
	if r.Name != "" {
		p["name"] = r.Name
	}
	if r.Action != "" {
		p["action"] = r.Action
	}
	if r.ReasonParams != nil {
		p["reason_params"] = r.ReasonParams
	}
	return p
}

func doneParams(items []jobDoneItem) []interface{} {
	if items == nil {
		return nil
	}
	out := make([]interface{}, len(items))
	for i, it := range items {
		out[i] = it.toParams()
	}
	return out
}

func downloadParams(items []downloadDoneItem) []interface{} {
	if items == nil {
		return nil
	}
	out := make([]interface{}, len(items))
	for i, it := range items {
		out[i] = it.toParams()
	}
	return out
}

// maxIssueSummaryItems 限制任务 summary 里逐项明细的长度；失败规模很大时
// 快照随失败数线性膨胀，保留前 1000 条供排障/重试，完整计数另放 failed_total。
const maxIssueSummaryItems = 1000

func issueParams(items []jobIssueItem) []interface{} {
	if items == nil {
		return nil
	}
	n := len(items)
	if n > maxIssueSummaryItems {
		n = maxIssueSummaryItems
	}
	out := make([]interface{}, n)
	for i := 0; i < n; i++ {
		out[i] = items[i].toParams()
	}
	return out
}

// issueIDList 保存完整的失败曲目 ID 列表（去重、不截断）：明细可以只留前 1000 条，
// 但「重试失败项」必须覆盖全部失败曲目，不能因为显示截断悄悄漏掉后面的。
func issueIDList(items []jobIssueItem) []string {
	if len(items) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(items))
	out := make([]string, 0, len(items))
	for _, it := range items {
		id := strings.TrimSpace(it.ID)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

// keepOldCoverOnFlushFailure 处理「复检封面读取/落盘失败」。不能简单删掉字段：
// MergeTrackSave 会把「base 有、next 没有」当成任务主动删除，连曲库里原本有效的
// 封面一起抹掉。旧封面仍在磁盘上时把字段还原成旧值，合并会保留曲库当前封面，
// 用户看到的是一张可能不够新的图，而不是 404。
// 旧路径不存在（记录本来就指向失效文件）时清空，别把 404 继续留在曲库。
func keepOldCoverOnFlushFailure(fresh *model.Track, rec model.Track) {
	old := rec.CoverEmbeddedPath
	if old != "" {
		if st, err := os.Stat(old); err == nil && st.Size() > 0 && st.Mode().IsRegular() {
			fresh.ClearCoverRef()
			if rec.CoverHash != "" {
				fresh.SetCoverRef(old, rec.CoverHash)
			} else {
				fresh.CoverEmbeddedPath = old
			}
			return
		}
	}
	fresh.ClearCoverRef()
}

// RecheckTrack 在单曲复检后保留扫描阶段才有的
// 专辑/歌手归并、纯音乐标记、人工标记与联网核对结论，别被 inspect 的临时值覆盖。
func RecheckTrack(rec model.Track, lrcPath string, cfg LyricConfig) model.Track {
	path := rec.Path
	scanCfg := scan.Config{BiMode: cfg.Bi, WriteInstrumentalLRC: cfg.WriteInstrumentalLRC}
	hint := scan.InspectHint{}
	if rec.HasLrcTrans() {
		// 来源标记要带进复检：复检只重算文件状态，不重新拉歌词，丢了它
		// 「平台明确没有译文」的降级判断就失效了。
		hint = scan.InspectHint{LrcTransKnown: true, LrcTrans: rec.LrcTrans}
	}
	fresh := scan.InspectTrackWithHint(path, lrcPath, scanCfg, hint)
	audioReadFailed := scan.AudioReadFailed(fresh)
	scan.ClearAudioReadError(&fresh)
	if audioReadFailed {
		// 读音频失败时 InspectTrack 只能退回文件名/目录名和空标签。这份兜底结果
		// 一旦交给 MergeTrackSave，title/artist/album/tag_*/duration 都会被覆盖成
		// 假值。整条记录按旧值原样返回，只刷新 sig（文件确实可能被移动过），
		// 让上层保存成为 no-op；等文件恢复可读后再由下一次复检更新元数据。
		out := rec.Clone()
		// 元数据沿旧值，但旧封面字段仍要过一遍有效文件检查：封面可能已被 GC
		// 删除或原本就是目录，不能把一条失效路径继续留在曲库。
		keepOldCoverOnFlushFailure(&out, rec)
		out.Sig = scan.TrackSig(path, scan.LrcSigArr(lrcPath), scanCfg)
		fix.ApplyVerdict(&out, scan.RulesVer)
		return out
	}
	// 读音频成功但不是每条都带封面：此时才允许用旧封面兜底落盘失败。
	if cp := fresh.CoverEmbeddedPath; cp != "" && !scan.FlushEmbeddedCoverPath(cp) {
		// InspectTrack 的单曲路径只把新内嵌封面放进全局暂存，真正落盘要显式 flush；
		// 生产上只有扫描任务会调用 ScanResult.FlushEmbeddedCovers，单曲复检这条路
		// 不 flush 就会把「还没写出来的缓存路径」交给 SaveTrackBatch，接口随后 404。
		// 只落盘这一条记录的封面：整表 flush 会把并发请求的暂存一起消耗掉。
		keepOldCoverOnFlushFailure(&fresh, rec)
	}
	restored := fresh.Clone()
	carryRecheckState(rec, &restored)
	// scan.InspectTrack 只负责读取文件状态，不生成扫描签名；复检后必须按当前文件
	// 重新计算 sig，否则歌词/标签写完后曲库仍留着旧签名，下一次增量扫描会
	// 误判为“文件没变”，合并时也会把旧签名带回去。
	restored.Sig = scan.TrackSig(path, scan.LrcSigArr(lrcPath), scanCfg)
	fix.ApplyVerdict(&restored, scan.RulesVer)
	return restored
}

// carryRecheckState 把扫描阶段才有的归并/人工/联网核对字段从旧记录带到复检结果上。
// 旧实现对 Obj map 的键白名单复制改为字段与 Extra 键逐项复制，保持同样的“旧记录有才覆盖”。
func carryRecheckState(src model.Track, dst *model.Track) {
	if src.AlbumID != "" {
		dst.AlbumID = src.AlbumID
	}
	if src.ArtistID != "" {
		dst.ArtistID = src.ArtistID
	}
	if src.AlbumArtist != "" {
		dst.AlbumArtist = src.AlbumArtist
	}
	if src.Instrumental {
		dst.Instrumental = true
	}
	if src.Perfect {
		dst.Perfect = true
	}
	if src.Verify != nil {
		dst.SetVerify(src.Verify.Clone())
	}
	dst.ManualState = src.ManualState.Clone()
	dst.Manual = src.Manual
	if src.AlbumArtistKind != "" {
		dst.SetAlbumArtistKind(src.AlbumArtistKind)
	}
	if src.AlbumArtistShare != 0 {
		dst.SetAlbumArtistShare(src.AlbumArtistShare)
	}
	if src.ArtistMain != "" {
		dst.ArtistMain = src.ArtistMain
	}
	if src.ArtistRaw != "" {
		dst.ArtistRaw = src.ArtistRaw
	}
	if src.ArtistFeat != nil {
		dst.ArtistFeat = append([]string(nil), src.ArtistFeat...)
	}
	if src.ArtistKind != "" {
		dst.ArtistKind = src.ArtistKind
	}
	if src.InstrumentalBy != "" {
		dst.InstrumentalBy = src.InstrumentalBy
	}
	if src.Rules != "" {
		dst.Rules = src.Rules
	}
	if src.FixedActions != nil {
		dst.FixedActions = model.CloneValue(src.FixedActions).([]any)
	}
	if src.PrevID != "" {
		dst.PrevID = src.PrevID
	}
	if src.LyricReview != "" {
		dst.LyricReview = src.LyricReview
	}
	if src.LyricReviewCode != "" {
		dst.LyricReviewCode = src.LyricReviewCode
	}
	if src.LyricReviewParams != nil {
		p := *src.LyricReviewParams
		dst.LyricReviewParams = &p
	}
	if src.EditedAt != 0 {
		dst.EditedAt = src.EditedAt
	}
	if src.AutoSig != "" {
		dst.AutoSig = src.AutoSig
	}
	if src.AutoAt != 0 {
		dst.AutoAt = src.AutoAt
	}
	if src.AutoTry != 0 {
		dst.AutoTry = src.AutoTry
	}
	if src.AutoTrySig != "" {
		dst.AutoTrySig = src.AutoTrySig
	}
	if src.HasLrcTrans() {
		dst.SetLrcTrans(src.LrcTrans)
	}
}

// lyricReviewParams 是低覆盖直取提示的结构化参数，JSON 键保持旧协议。
type lyricReviewParams = model.LyricReviewParams

// ApplyLyricReview 按候选复核结论写入或清除曲目上的待确认提示。
// 返回更新后的曲目，调用方必须使用返回值（旧 map 键会一并从 Extras 中移除）。
func ApplyLyricReview(rec model.Track, pr *match.PickResult) model.Track {
	out := rec.Clone()
	if pr != nil && pr.How == "direct_lowcov" {
		out.LyricReview = fmt.Sprintf("平台槽位歌词覆盖 %.0f%%、末尾空白 %.0fs，建议试听确认",
			pr.Quality.Coverage*100, pr.Quality.TailGap)
		out.LyricReviewCode = "lyric_review_lowcov"
		out.LyricReviewParams = &model.LyricReviewParams{
			Coverage: fmt.Sprintf("%.0f", pr.Quality.Coverage*100),
			TailGap:  fmt.Sprintf("%.0f", pr.Quality.TailGap),
		}
		return out
	}
	out.ClearLyricReview()
	return out
}

// dbSnapshot 读取一份可安全遍历的完整曲库快照（无损检测等需要 Albums/Stats/Extra
// 全字段的任务使用；扫描任务改用下面的轻量快照，避免每次全库深拷贝）。
func dbSnapshot() *model.Library {
	var snap *model.Library
	store.DbRead(func(lib *model.Library) {
		snap = lib.Clone()
	})
	return snap
}

// scanSnapshotFromLibrary 生成扫描需要的只读写时复制快照：拷贝顶层索引 map/slice，
// 不深拷贝每首曲目的 map/切片，也不复制扫描用不到的 Stats/Extra。
// 前提是曲库写路径只替换顶层条目（store.Change.SetTrack/SetAlbum），不原地修改旧
// Track/Album 的嵌套容器；扫描侧只读旧记录并在新 map 里构造结果，不回写旧对象。
func scanSnapshotFromLibrary(lib *model.Library) *model.Library {
	if lib == nil {
		return &model.Library{}
	}
	snap := &model.Library{Updated: lib.Updated, Rev: lib.Rev}
	if lib.Tracks != nil {
		snap.Tracks = make(map[string]model.Track, len(lib.Tracks))
		for id, t := range lib.Tracks {
			snap.Tracks[id] = t
		}
	}
	if lib.Albums != nil {
		snap.Albums = make(map[string]model.Album, len(lib.Albums))
		for id, a := range lib.Albums {
			snap.Albums[id] = a
		}
	}
	if lib.AlbumMeta != nil {
		snap.AlbumMeta = make(map[string]model.Album, len(lib.AlbumMeta))
		for id, a := range lib.AlbumMeta {
			snap.AlbumMeta[id] = a
		}
	}
	if len(lib.Orphans) > 0 {
		snap.Orphans = append([]string(nil), lib.Orphans...)
	}
	return snap
}

func dbScanSnapshot() *model.Library {
	var snap *model.Library
	store.DbRead(func(lib *model.Library) {
		snap = scanSnapshotFromLibrary(lib)
	})
	return snap
}

func parseStringList(v interface{}) []string { return core.ParseStringList(v) }

func stringSetOf(list []string) map[string]bool {
	set := make(map[string]bool, len(list))
	for _, s := range list {
		set[s] = true
	}
	return set
}

func saveTracks(repo library.TrackRepository, recs, bases []model.Track) error {
	return repo.SaveTracks(recs, bases)
}

func idsInAlbums(repo library.TrackRepository, albumIDs []string) []string {
	if len(albumIDs) == 0 {
		return nil
	}
	want := make(map[string]bool, len(albumIDs))
	for _, id := range albumIDs {
		want[id] = true
	}
	var out []string
	// 用 Each 只读遍历，避免为筛选范围把整库深拷贝一份；集合查找把
	// 大范围批量操作从 O(曲目数 × 选中专辑数) 降到 O(曲目数)。
	repo.Each(func(t model.Track) {
		if want[t.AlbumID] {
			out = append(out, t.ID)
		}
	})
	return out
}

// ForgetTrackByPath 直接从曲库索引里删掉指向该路径的记录。撤销入库后库里的
// 文件已经搬回待整理目录，若等下一次扫描，曲目会以"文件不存在"的幽灵形态
// 继续留在列表里：最近入库仍显示已入库、点播放 404。只删 tracks，专辑/歌手
// 骨架留给下一次扫描重算（留着空壳比留着幽灵曲目安全）。
func ForgetTrackByPath(path string) bool {
	p := strings.TrimSpace(path)
	if p == "" {
		return false
	}
	removed := false
	err := store.DbChange(func(lib *model.Library, ch *store.Change) {
		for id, t := range lib.Tracks {
			if core.AbsEqual(t.Path, p) {
				ch.DelTrack(id)
				removed = true
			}
		}
	})
	if err != nil {
		store.Logf("WARN", "Failed to drop the track index after revert: "+err.Error())
		return false
	}
	return removed
}
