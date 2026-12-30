package fix

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/library"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
)

func recheckTrackPtr(o map[string]any) *model.Track {
	t := codec.TrackFromObj(o)
	return &t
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
	merged := codec.Obj(library.MergeTrackSave(recheckTrackPtr(base), codec.TrackFromObj(fresh), recheckTrackPtr(cur)))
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
	if got := codec.Obj(library.MergeTrackSave(recheckTrackPtr(base), codec.TrackFromObj(fresh), recheckTrackPtr(cur2)))["cover_embedded_path"]; got != newer {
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
