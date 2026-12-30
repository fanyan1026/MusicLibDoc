package jobs

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/library"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
)

func trackPtrFromObj(o map[string]any) *model.Track {
	t := codec.TrackFromObj(o)
	return &t
}

// 复检后的 sig 必须与扫描阶段用同一个函数构造，否则元素个数不同会让
// SameSig 永远为 false：修过的曲目下次扫描失去 reused 快路径，
// auto_try_sig 也被误判为文件变更而重置重试次数。
func TestRecheckTrackSigMatchesScanSig(t *testing.T) {
	path := "/music/artist/album/song.flac"
	lrc := "/music/artist/album/song.lrc"
	for _, bi := range []string{"", "std", "standard"} {
		cfg := LyricConfig{Bi: bi}
		rec := map[string]any{"path": path, "lrc_path": lrc}

		fresh := codec.Obj(RecheckTrack(codec.TrackFromObj(rec), lrc, cfg))
		got, ok := fresh["sig"].([]interface{})
		if !ok || len(got) != 4 {
			t.Fatalf("bi=%q 复检 sig 应为 4 元素，实际 %v (%T)", bi, fresh["sig"], fresh["sig"])
		}
		want := scan.TrackSig(path, scan.LrcSigArr(lrc), scan.Config{BiMode: bi})
		if !scan.SameSig(got, want) {
			t.Fatalf("bi=%q 复检 sig 与扫描 sig 不一致：got=%v want=%v", bi, got, want)
		}
	}
}

// 复检 sig 必须随 bi 模式变化而不同 —— 这是第 4 个元素存在的意义。
func TestRecheckTrackSigVariesByBi(t *testing.T) {
	path := "/music/a/b/c.flac"
	lrc := ""
	// "" 与 "std" 都归一到 std；"inter" 才是另一种模式（normalizeBiMode）。
	sigStd := codec.Obj(RecheckTrack(codec.TrackFromObj(map[string]any{"path": path, "lrc_path": lrc}), lrc, LyricConfig{Bi: "std"}))["sig"]
	sigInter := codec.Obj(RecheckTrack(codec.TrackFromObj(map[string]any{"path": path, "lrc_path": lrc}), lrc, LyricConfig{Bi: "inter"}))["sig"]
	if scan.SameSig(sigStd, sigInter) {
		t.Fatalf("不同 bi 模式不应得到相同签名：%v", sigStd)
	}
}

func TestRecheckUnreadableAudioKeepsOldCover(t *testing.T) {
	dir := t.TempDir()
	oldCover := filepath.Join(dir, "old.jpg")
	if err := os.WriteFile(oldCover, []byte("jpeg"), 0o644); err != nil {
		t.Fatal(err)
	}
	base := map[string]any{
		"id":                  "a",
		"path":                filepath.Join(dir, "missing.flac"),
		"title":               "原来的标题",
		"artist":              "原来的歌手",
		"album":               "原来的专辑",
		"tag_year":            "2001",
		"duration":            float64(180),
		"cover_embedded_path": oldCover,
		"cover_hash":          "0123456789abcdef",
	}
	freshTrack := RecheckTrack(codec.TrackFromObj(base), "", LyricConfig{})
	fresh := codec.Obj(freshTrack)
	if fresh["cover_embedded_path"] != oldCover || fresh["cover_hash"] != "0123456789abcdef" {
		t.Fatalf("读音频失败时应沿用旧封面：%v %v", fresh["cover_embedded_path"], fresh["cover_hash"])
	}
	// 读音频失败时 InspectTrack 只能给文件名/目录名兜底值；这类假值绝不能覆盖
	// 曲库中原本有效的元数据。
	for _, k := range []string{"title", "artist", "album", "tag_year", "duration"} {
		if fresh[k] != base[k] {
			t.Fatalf("读音频失败后 %s 被兜底值覆盖：got %v want %v", k, fresh[k], base[k])
		}
	}
	if scan.AudioReadFailed(freshTrack) {
		t.Fatal("内部读音频失败标记不应泄漏到复检结果")
	}
	if got := codec.Obj(library.MergeTrackSave(trackPtrFromObj(base), codec.TrackFromObj(fresh), trackPtrFromObj(core.CopyObj(base))))["cover_embedded_path"]; got != oldCover {
		t.Fatalf("合并后旧封面被误删：%v", got)
	}
}

func TestRecheckUnreadableAudioDropsMissingCover(t *testing.T) {
	dir := t.TempDir()
	base := map[string]any{
		"id":                  "a",
		"path":                filepath.Join(dir, "missing.flac"),
		"title":               "原来的标题",
		"cover_embedded_path": filepath.Join(dir, "gone.jpg"),
		"cover_hash":          "0123456789abcdef",
	}
	fresh := codec.Obj(RecheckTrack(codec.TrackFromObj(base), "", LyricConfig{}))
	if _, ok := fresh["cover_embedded_path"]; ok {
		t.Fatalf("旧封面文件不存在时必须清空路径：%v", fresh)
	}
	if _, ok := fresh["cover_hash"]; ok {
		t.Fatalf("旧封面文件不存在时必须清空 hash：%v", fresh)
	}
	if fresh["title"] != "原来的标题" {
		t.Fatalf("其他元数据仍应保留：%v", fresh["title"])
	}
}

// 复检封面落盘失败（常见是复用旧图时 mtime 刷新被 ACL 拒绝）时，不能把字段
// 当成「任务主动删除」，否则合并会把曲库里原本有效的封面一起抹掉。这里固定
// 「保留旧图」的语义：旧图仍在磁盘上就沿用，原本没有（或文件已失效）才清空。
func TestRecheckCoverFlushFailureKeepsOldCover(t *testing.T) {
	dir := t.TempDir()
	oldCover := filepath.Join(dir, "old.jpg")
	if err := os.WriteFile(oldCover, []byte("jpeg"), 0o644); err != nil {
		t.Fatal(err)
	}
	base := map[string]any{
		"id":                  "a",
		"title":               "歌",
		"cover_embedded_path": oldCover,
		"cover_hash":          "0123456789abcdef",
	}
	fresh := map[string]any{
		"id":                  "a",
		"title":               "歌",
		"cover_embedded_path": filepath.Join(dir, "new.jpg"),
		"cover_hash":          "fedcba9876543210",
	}
	freshTrack := codec.TrackFromObj(fresh)
	keepOldCoverOnFlushFailure(&freshTrack, codec.TrackFromObj(base))
	fresh = codec.Obj(freshTrack)
	if fresh["cover_embedded_path"] != oldCover || fresh["cover_hash"] != "0123456789abcdef" {
		t.Fatalf("落盘失败应沿用旧封面字段：%v %v", fresh["cover_embedded_path"], fresh["cover_hash"])
	}
	cur := core.CopyObj(base)
	cur["title"] = "任务运行期间改过的标题"
	merged := codec.Obj(library.MergeTrackSave(trackPtrFromObj(base), codec.TrackFromObj(fresh), trackPtrFromObj(cur)))
	if merged["cover_embedded_path"] != oldCover || merged["cover_hash"] != "0123456789abcdef" {
		t.Fatalf("合并后曲库封面被误删：%v", merged)
	}
	if merged["title"] != "任务运行期间改过的标题" {
		t.Fatalf("其他字段仍应按三方合并保留最新值：%v", merged["title"])
	}
	// 复检期间曲库把封面换成了更新的图：任务没改动封面就应保留当前值。
	newer := filepath.Join(dir, "newer.jpg")
	cur2 := core.CopyObj(base)
	cur2["cover_embedded_path"] = newer
	cur2["cover_hash"] = "aaaabbbbccccdddd"
	if got := codec.Obj(library.MergeTrackSave(trackPtrFromObj(base), codec.TrackFromObj(fresh), trackPtrFromObj(cur2)))["cover_embedded_path"]; got != newer {
		t.Fatalf("并发更新的封面应优先保留：%v", got)
	}

	// 原来就没有封面：只能清空，不能留一条指向不存在文件的路径。
	empty := codec.TrackFromObj(map[string]any{"id": "b", "cover_embedded_path": filepath.Join(dir, "new.jpg"), "cover_hash": "x"})
	keepOldCoverOnFlushFailure(&empty, model.Track{ID: "b"})
	if _, ok := codec.Obj(empty)["cover_embedded_path"]; ok {
		t.Fatal("无旧封面时必须清空路径")
	}
	if _, ok := codec.Obj(empty)["cover_hash"]; ok {
		t.Fatal("无旧封面时必须清空 hash")
	}

	// 旧记录指向的文件已经不在了：沿用只会把 404 继续留在曲库，必须清空。
	gone := codec.TrackFromObj(map[string]any{"id": "c", "cover_embedded_path": filepath.Join(dir, "gone.jpg"), "cover_hash": "deadbeefdeadbeef"})
	keepOldCoverOnFlushFailure(&gone, codec.TrackFromObj(map[string]any{"id": "c", "cover_embedded_path": filepath.Join(dir, "gone.jpg"), "cover_hash": "deadbeefdeadbeef"}))
	if _, ok := codec.Obj(gone)["cover_embedded_path"]; ok {
		t.Fatal("旧封面文件不存在时必须清空路径")
	}
}
