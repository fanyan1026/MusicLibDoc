package jobs

import (
	"fmt"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/fix"
	"github.com/fanyan1026/MusicLibDoc/internal/library"
	"github.com/fanyan1026/MusicLibDoc/internal/match"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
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

// RecheckTrack 委托给 fix.RecheckTrack，保留任务层既有调用签名。
func RecheckTrack(rec model.Track, lrcPath string, cfg LyricConfig) model.Track {
	return fix.RecheckTrack(rec, lrcPath, cfg)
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
