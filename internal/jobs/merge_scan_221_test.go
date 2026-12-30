package jobs

import (
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
	"github.com/fanyan1026/MusicLibDoc/internal/tracksig"
	"os"
	"path/filepath"
	"testing"
)

func writeTestLRC(t *testing.T, dir, name string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte("[00:01.00]hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// 扫描期间用户写了 B.lrc（当前库已登记 B、edited_at 在扫描开始后），
// 扫描快照里仍是 A.lrc；两份文件都存在时不能再回退到 A。
func TestMergeScanPrefersCurrentLRCWrittenAfterScanStart(t *testing.T) {
	dir := t.TempDir()
	a := writeTestLRC(t, dir, "a.lrc")
	b := writeTestLRC(t, dir, "b.lrc")
	cur := map[string]any{"tracks": map[string]any{"x": map[string]any{
		"id": "x", "lrc_path": b, "lrc_name": "b.lrc",
		"edited_at": float64(300), "status": "ok", "issue_count": float64(0),
		"sig": []interface{}{"new-sig"}, "inline_key": "LYRICS",
	}}}
	next := map[string]any{"tracks": map[string]any{"x": map[string]any{
		"id": "x", "lrc_path": a, "lrc_name": "a.lrc",
		"status": "warning", "issue_count": float64(2),
		"sig": []interface{}{"old-sig"}, "inline_key": "",
	}}}

	mergeScanForTest(cur, next, 200, nil, nil)
	got := next["tracks"].(map[string]any)["x"].(map[string]any)
	if core.Str(got["lrc_path"]) != b || core.Str(got["lrc_name"]) != "b.lrc" {
		t.Fatalf("扫描期间写入的新歌词路径应保留，got=%v", got["lrc_path"])
	}
	if core.Str(got["status"]) != "ok" || core.NumOr(got["issue_count"], 0) != 0 {
		t.Fatalf("扫描期间编辑后的状态应保留：%v", got)
	}
	if !tracksig.SameSig(got["sig"], []interface{}{"new-sig"}) || core.Str(got["inline_key"]) != "LYRICS" {
		t.Fatalf("编辑后的签名/内嵌歌词字段应保留：%v", got)
	}
}

// 当前记录在扫描开始前就存在，扫描期间没有歌词编辑：扫描发现的新 B 仍然有效，
// 不能因为当前库还留着旧 A 就把扫描结果改回 A。
func TestMergeScanKeepsNewScanLRCWhenCurrentUntouched(t *testing.T) {
	dir := t.TempDir()
	a := writeTestLRC(t, dir, "a.lrc")
	b := writeTestLRC(t, dir, "b.lrc")
	cur := map[string]any{"tracks": map[string]any{"x": map[string]any{
		"id": "x", "lrc_path": a, "lrc_name": "a.lrc", "edited_at": float64(100),
	}}}
	next := map[string]any{"tracks": map[string]any{"x": map[string]any{
		"id": "x", "lrc_path": b, "lrc_name": "b.lrc",
	}}}

	mergeScanForTest(cur, next, 200, nil, nil)
	if got := core.Str(next["tracks"].(map[string]any)["x"].(map[string]any)["lrc_path"]); got != b {
		t.Fatalf("当前记录未被编辑时扫描发现的新歌词应保留，got=%s", got)
	}
}

// 生产扫描传入预查表后，合并不能再自己 stat：即使预查表标记存在，
// 也不能因为文件当前不可见而改回扫描路径。
func TestMergeScanUsesPrecomputedPathState(t *testing.T) {
	dir := t.TempDir()
	a := writeTestLRC(t, dir, "a.lrc")
	missing := filepath.Join(dir, "missing.lrc")
	cur := map[string]any{"tracks": map[string]any{"x": map[string]any{
		"id": "x", "lrc_path": missing, "edited_at": float64(300),
	}}}
	next := map[string]any{"tracks": map[string]any{"x": map[string]any{
		"id": "x", "lrc_path": a, "lrc_name": "a.lrc",
	}}}

	mergeScanForTest(cur, next, 200, map[string]bool{missing: true, a: true}, nil)
	if got := core.Str(next["tracks"].(map[string]any)["x"].(map[string]any)["lrc_path"]); got != missing {
		t.Fatalf("预查表认为当前路径存在时应保留当前路径，got=%s", got)
	}
}

// 当前库有编辑记录但当前路径文件已被删掉时，应回退到扫描结果里的现存路径。
func TestMergeScanDropsMissingCurrentLRC(t *testing.T) {
	dir := t.TempDir()
	a := writeTestLRC(t, dir, "a.lrc")
	missing := filepath.Join(dir, "missing.lrc")
	cur := map[string]any{"tracks": map[string]any{"x": map[string]any{
		"id": "x", "lrc_path": missing, "edited_at": float64(300),
	}}}
	next := map[string]any{"tracks": map[string]any{"x": map[string]any{
		"id": "x", "lrc_path": a, "lrc_name": "a.lrc",
	}}}

	mergeScanForTest(cur, next, 200, nil, nil)
	if got := core.Str(next["tracks"].(map[string]any)["x"].(map[string]any)["lrc_path"]); got != a {
		t.Fatalf("当前路径文件不存在时应保留扫描路径，got=%s", got)
	}
}

// 预查只应 stat 路径发生变化的曲目；路径没变时合并根本不会读取预查表，
// 全量 stat 会让增量扫描凭空多出 2N 次 NAS I/O。取消后也不能继续跑。
func TestMergeScanKeepsConcurrentTagRefresh(t *testing.T) {
	cur := map[string]any{"tracks": map[string]any{"x": map[string]any{
		"id": "x", "path": "/music/x.mp3", "title": "新标题", "artist": "新歌手",
		"album_name": "新专辑", "cover_embedded_path": "/cache/new.jpg", "edited_at": float64(300),
	}}}
	next := map[string]any{"tracks": map[string]any{"x": map[string]any{
		"id": "x", "path": "/music/x.mp3", "title": "旧标题", "artist": "旧歌手",
		"album_name": "旧专辑", "cover_embedded_path": "/cache/old.jpg",
	}}}
	mergeScanForTest(cur, next, 200, map[string]bool{}, nil)
	got := next["tracks"].(map[string]any)["x"].(map[string]any)
	if got["title"] != "新标题" || got["artist"] != "新歌手" || got["album_name"] != "新专辑" || got["cover_embedded_path"] != "/cache/new.jpg" {
		t.Fatalf("扫描回滚了并发标签/封面复检结果：%v", got)
	}
}

func TestMergeScanKeepsRenameAndDropsMissingOldPath(t *testing.T) {
	cur := map[string]any{"tracks": map[string]any{"new": map[string]any{
		"id": "new", "path": "/music/new.mp3", "name": "new.mp3", "edited_at": float64(300),
	}}}
	next := map[string]any{"tracks": map[string]any{"old": map[string]any{
		"id": "old", "path": "/music/old.mp3", "name": "old.mp3",
	}}}
	files, ok := lrcExistsFromSnapshot(cur, next, nil)
	if !ok || files["/music/old.mp3"] {
		t.Fatalf("改名旧路径预查结果错误：%v", files)
	}
	mergeScanForTest(cur, next, 200, files, nil)
	if len(next["tracks"].(map[string]any)) != 1 || next["tracks"].(map[string]any)["new"] == nil || next["tracks"].(map[string]any)["old"] != nil {
		t.Fatalf("并发改名后旧 ID 复活或新 ID 丢失：%v", next["tracks"].(map[string]any))
	}
}

func TestLRCPathExistsOnlyChecksChangedPathsAndHonorsCancel(t *testing.T) {
	dir := t.TempDir()
	same := writeTestLRC(t, dir, "same.lrc")
	oldPath := writeTestLRC(t, dir, "old.lrc")
	newPath := writeTestLRC(t, dir, "new.lrc")
	snap := map[string]any{"tracks": map[string]any{
		"same": map[string]any{"id": "same", "lrc_path": same},
		"diff": map[string]any{"id": "diff", "lrc_path": oldPath},
	}}
	next := map[string]any{"tracks": map[string]any{
		"same": map[string]any{"id": "same", "lrc_path": same},
		"diff": map[string]any{"id": "diff", "lrc_path": newPath},
	}}

	files, ok := lrcExistsFromSnapshot(snap, next, nil)
	if !ok {
		t.Fatal("未取消时预查应完成")
	}
	if _, statted := files[same]; statted {
		t.Fatalf("路径未变化的曲目不应被 stat：%v", files)
	}
	if !files[oldPath] || !files[newPath] {
		t.Fatalf("路径变化的两个文件都应被预查：%v", files)
	}

	if _, ok := lrcExistsFromSnapshot(snap, next, func() bool { return true }); ok {
		t.Fatal("已取消时预查应中止并返回 false")
	}
}

// lrcExistsFromSnapshot 从完整快照里取当前歌词路径后交给轻量索引版本，
// 与生产扫描在写锁外预查的做法一致。
func lrcExistsFromSnapshot(snap map[string]any, extra map[string]any, cancelled func() bool) (map[string]bool, bool) {
	snapTracks, _ := snap["tracks"].(map[string]any)
	cur := make(map[string]string, len(snapTracks))
	for id, cv := range snapTracks {
		if ct, ok := cv.(map[string]any); ok {
			cur[id] = core.Str(ct["lrc_path"])
		}
	}
	return lrcPathExistsFromPaths(cur, codec.LibraryFromObj(extra), cancelled)
}
