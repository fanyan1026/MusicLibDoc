package main

import (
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
	cur := Obj{"tracks": Obj{"x": Obj{
		"id": "x", "lrc_path": b, "lrc_name": "b.lrc",
		"edited_at": float64(300), "status": "ok", "issue_count": float64(0),
		"sig": []interface{}{"new-sig"}, "inline_key": "LYRICS",
	}}}
	next := Obj{"tracks": Obj{"x": Obj{
		"id": "x", "lrc_path": a, "lrc_name": "a.lrc",
		"status": "warning", "issue_count": float64(2),
		"sig": []interface{}{"old-sig"}, "inline_key": "",
	}}}

	mergeScanWithCurrent(cur, next, 200)
	got := dbTracks(next)["x"].(Obj)
	if str(got["lrc_path"]) != b || str(got["lrc_name"]) != "b.lrc" {
		t.Fatalf("扫描期间写入的新歌词路径应保留，got=%v", got["lrc_path"])
	}
	if str(got["status"]) != "ok" || numOr(got["issue_count"], 0) != 0 {
		t.Fatalf("扫描期间编辑后的状态应保留：%v", got)
	}
	if !sameSig(got["sig"], []interface{}{"new-sig"}) || str(got["inline_key"]) != "LYRICS" {
		t.Fatalf("编辑后的签名/内嵌歌词字段应保留：%v", got)
	}
}

// 当前记录在扫描开始前就存在，扫描期间没有歌词编辑：扫描发现的新 B 仍然有效，
// 不能因为当前库还留着旧 A 就把扫描结果改回 A。
func TestMergeScanKeepsNewScanLRCWhenCurrentUntouched(t *testing.T) {
	dir := t.TempDir()
	a := writeTestLRC(t, dir, "a.lrc")
	b := writeTestLRC(t, dir, "b.lrc")
	cur := Obj{"tracks": Obj{"x": Obj{
		"id": "x", "lrc_path": a, "lrc_name": "a.lrc", "edited_at": float64(100),
	}}}
	next := Obj{"tracks": Obj{"x": Obj{
		"id": "x", "lrc_path": b, "lrc_name": "b.lrc",
	}}}

	mergeScanWithCurrent(cur, next, 200)
	if got := str(dbTracks(next)["x"].(Obj)["lrc_path"]); got != b {
		t.Fatalf("当前记录未被编辑时扫描发现的新歌词应保留，got=%s", got)
	}
}

// 生产扫描传入预查表后，合并不能再自己 stat：即使预查表标记存在，
// 也不能因为文件当前不可见而改回扫描路径。
func TestMergeScanUsesPrecomputedPathState(t *testing.T) {
	dir := t.TempDir()
	a := writeTestLRC(t, dir, "a.lrc")
	missing := filepath.Join(dir, "missing.lrc")
	cur := Obj{"tracks": Obj{"x": Obj{
		"id": "x", "lrc_path": missing, "edited_at": float64(300),
	}}}
	next := Obj{"tracks": Obj{"x": Obj{
		"id": "x", "lrc_path": a, "lrc_name": "a.lrc",
	}}}

	mergeScanWithCurrentFiles(cur, next, 200, map[string]bool{missing: true, a: true})
	if got := str(dbTracks(next)["x"].(Obj)["lrc_path"]); got != missing {
		t.Fatalf("预查表认为当前路径存在时应保留当前路径，got=%s", got)
	}
}

// 当前库有编辑记录但当前路径文件已被删掉时，应回退到扫描结果里的现存路径。
func TestMergeScanDropsMissingCurrentLRC(t *testing.T) {
	dir := t.TempDir()
	a := writeTestLRC(t, dir, "a.lrc")
	missing := filepath.Join(dir, "missing.lrc")
	cur := Obj{"tracks": Obj{"x": Obj{
		"id": "x", "lrc_path": missing, "edited_at": float64(300),
	}}}
	next := Obj{"tracks": Obj{"x": Obj{
		"id": "x", "lrc_path": a, "lrc_name": "a.lrc",
	}}}

	mergeScanWithCurrent(cur, next, 200)
	if got := str(dbTracks(next)["x"].(Obj)["lrc_path"]); got != a {
		t.Fatalf("当前路径文件不存在时应保留扫描路径，got=%s", got)
	}
}

// 预查只应 stat 路径发生变化的曲目；路径没变时合并根本不会读取预查表，
// 全量 stat 会让增量扫描凭空多出 2N 次 NAS I/O。取消后也不能继续跑。
func TestLRCPathExistsOnlyChecksChangedPathsAndHonorsCancel(t *testing.T) {
	dir := t.TempDir()
	same := writeTestLRC(t, dir, "same.lrc")
	oldPath := writeTestLRC(t, dir, "old.lrc")
	newPath := writeTestLRC(t, dir, "new.lrc")
	snap := Obj{"tracks": Obj{
		"same": Obj{"id": "same", "lrc_path": same},
		"diff": Obj{"id": "diff", "lrc_path": oldPath},
	}}
	next := Obj{"tracks": Obj{
		"same": Obj{"id": "same", "lrc_path": same},
		"diff": Obj{"id": "diff", "lrc_path": newPath},
	}}

	files, ok := lrcPathExists(snap, next, nil)
	if !ok {
		t.Fatal("未取消时预查应完成")
	}
	if _, statted := files[same]; statted {
		t.Fatalf("路径未变化的曲目不应被 stat：%v", files)
	}
	if !files[oldPath] || !files[newPath] {
		t.Fatalf("路径变化的两个文件都应被预查：%v", files)
	}

	if _, ok := lrcPathExists(snap, next, func() bool { return true }); ok {
		t.Fatal("已取消时预查应中止并返回 false")
	}
}
