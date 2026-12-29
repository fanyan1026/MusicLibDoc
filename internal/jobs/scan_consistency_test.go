package jobs

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

// 回归：子目录读不了时，该子树下的旧记录不能被当作已删除。
func TestPreserveSkippedRecords(t *testing.T) {
	prev := map[string]any{
		"a": map[string]any{"id": "a", "path": "/music/broken/01.flac", "manual": map[string]any{"done": true}},
		"b": map[string]any{"id": "b", "path": "/music/ok/01.flac"},
		"c": map[string]any{"id": "c", "path": "/music/broken2/01.flac"},
	}
	next := map[string]any{
		"b": map[string]any{"id": "b", "path": "/music/ok/01.flac"},
	}
	keptList, kept := preserveSkippedRecords(
		tracksFromObjIndex(prev), tracksFromObjIndex(next), []string{"/music/broken"})
	if kept != 1 {
		t.Fatalf("应保留 1 首，实际 %d", kept)
	}
	tmap := objIndexFromTracks(keptList)
	if _, ok := tmap["a"]; !ok {
		t.Fatal("跳过目录下的曲目必须保留")
	}
	if _, ok := tmap["c"]; ok {
		t.Fatal("不在跳过目录下的曲目不能保留")
	}
	keptManual, _ := tmap["a"].(map[string]any)["manual"].(map[string]any)
	if keptManual["done"] != true {
		t.Fatalf("保留的旧记录应连人工标记一起保留：%v", tmap["a"])
	}
}

// 回归：可读的空挂载点不会进入 BadRoots，但上次有曲目、本次整根为 0 时
// 仍必须识别为可疑空根；本来就空的根、不可访问的根和正常根都不能误报。
func TestSuspiciousEmptyRoots(t *testing.T) {
	prev := map[string]any{
		"ok":      map[string]any{"path": "/music/ok/01.flac"},
		"lost":    map[string]any{"path": "/music/lost/01.flac"},
		"bad":     map[string]any{"path": "/music/bad/01.flac"},
		"sibling": map[string]any{"path": "/music/sibling2/01.flac"},
	}
	scanned := []map[string]any{{"path": "/music/ok/new.flac"}}
	roots := []string{"/music/ok", "/music/lost", "/music/empty", "/music/bad", "/music/sibling"}
	got := suspiciousEmptyRoots(testScanConfig(map[string]any{}), roots, tracksFromObjIndex(prev), tracksFromObjList(scanned), []string{"/music/bad"})
	if len(got) != 1 || got[0] != "/music/lost" {
		t.Fatalf("可疑空根=%v，应只有 /music/lost", got)
	}
}

// 旧库可能只有软链别名路径。空根保护统计上次曲目时必须把别名展开，
// 否则新增的别名删除范围会把空挂载点下的旧记录误删。
func TestSuspiciousEmptyRootsWithAliasRecords(t *testing.T) {
	base := t.TempDir()
	realRoot := filepath.Join(base, "pool", "music")
	if err := os.MkdirAll(realRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "music-link")
	if err := os.Symlink(realRoot, link); err != nil {
		t.Skipf("当前系统不允许创建软链: %v", err)
	}
	cfg := map[string]any{"music_dirs": []interface{}{realRoot, link}, "exclude_dirs": []interface{}{}}
	prev := map[string]any{"old": map[string]any{"path": filepath.Join(link, "01.flac")}}
	got := suspiciousEmptyRoots(testScanConfig(cfg), []string{realRoot}, tracksFromObjIndex(prev), nil, nil)
	if len(got) != 1 || got[0] != realRoot {
		t.Fatalf("别名旧记录应识别空根 %q，得到 %v", realRoot, got)
	}
}

// 全库扫描的空根保护要把软链别名映射到主根，否则拿别名和本次扫描结果
// 比较会永远判空；普通嵌套子根必须保留，才能发现单个子根变空。
func TestCanonicalTopRootsKeepsNestedAndMapsAlias(t *testing.T) {
	base := t.TempDir()
	realRoot := filepath.Join(base, "pool", "music")
	child := filepath.Join(realRoot, "album")
	if err := os.MkdirAll(child, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "music-link")
	if err := os.Symlink(realRoot, link); err != nil {
		t.Skipf("当前系统不允许创建软链: %v", err)
	}
	cfgAlias := map[string]any{"music_dirs": []interface{}{realRoot, link}, "exclude_dirs": []interface{}{}}
	if got := canonicalTopRoots(testScanConfig(cfgAlias), []string{link}); len(got) != 1 || got[0] != realRoot {
		t.Fatalf("别名根应映射到主根 %q，得到 %v", realRoot, got)
	}
	cfgNested := map[string]any{"music_dirs": []interface{}{realRoot, child}, "exclude_dirs": []interface{}{}}
	if got := canonicalTopRoots(testScanConfig(cfgNested), []string{realRoot, child}); len(got) != 2 || got[0] != realRoot || got[1] != child {
		t.Fatalf("普通嵌套子根应保留，得到 %v", got)
	}
}

// 回归：空扫描保护必须在「保留跳过目录 / 保留可疑空根旧记录」之前判断。
// 保留逻辑会把旧记录塞回 tmap，若用 len(tmap) 判断，全库 0 首会被掩盖：
// 页面显示「0 首」，曲库却被原样回写，也没有任何警告。
func TestEmptyScanNotMaskedByPreservedRecords(t *testing.T) {
	prev := map[string]any{}
	for i := 0; i < 6; i++ {
		id := "a" + string(rune('0'+i))
		prev[id] = map[string]any{"id": id, "path": "/music/a/" + id + ".flac"}
		id = "b" + string(rune('0'+i))
		prev[id] = map[string]any{"id": id, "path": "/music/b/" + id + ".flac"}
	}
	roots := []string{"/music/a", "/music/b"}
	scanned := []map[string]any{} // 两个根都可读，但一首都没扫到
	emptyRoots := suspiciousEmptyRoots(testScanConfig(map[string]any{}), roots, tracksFromObjIndex(prev), tracksFromObjList(scanned), nil)
	if len(emptyRoots) != 2 {
		t.Fatalf("两个根都应为可疑空根，实际 %v", emptyRoots)
	}
	keptList, kept := preserveSkippedRecords(tracksFromObjIndex(prev), tracksFromObjList(scanned), emptyRoots)
	if kept != len(prev) {
		t.Fatalf("可疑空根的旧记录应全部保留，实际 %d", kept)
	}
	// 旧写法用 tmap 判断会被保留的记录掩盖；必须用本次真实扫描数。
	if emptyScanBlocked(len(keptList), len(prev)) {
		t.Fatal("前提变了：保留记录后 tmap 非空，这正是旧写法的坑")
	}
	if !emptyScanBlocked(len(scanned), len(prev)) {
		t.Fatal("全库 0 首时必须触发空扫描保护，曲库不能被替换")
	}
}

// 回归：合并时删 cover_embedded 只能删副本，不能改当前库对象，
// 否则差集计算拿到的是被提前改过的旧值，写盘失败时内存也与磁盘不一致。
func TestMergeDoesNotMutateCurrentCoverEmbedded(t *testing.T) {
	curRec := map[string]any{"id": "x", "path": "/music/a/01.flac", "cover_embedded": "BASE64DATA"}
	nextRec := map[string]any{"id": "x", "path": "/music/a/01.flac", "cover_embedded": "BASE64DATA"}
	cur := map[string]any{"tracks": map[string]any{"x": curRec}}
	next := map[string]any{"tracks": map[string]any{"x": nextRec}}

	mergeScanForTest(cur, next, 0, nil, nil)

	if _, has := curRec["cover_embedded"]; !has {
		t.Fatal("当前库对象不能被合并过程改动")
	}
	if nt, _ := next["tracks"].(map[string]any)["x"].(map[string]any); nt != nil {
		if _, has := nt["cover_embedded"]; has {
			t.Fatal("写入的新库记录应已去掉内嵌封面字段")
		}
	}
}

// 合并时「扫描开始后被改写」的曲目会整份复制当前记录，这条路径也不能把
// 内嵌封面带回新库；同时当前库对象依旧不能被改。
func TestMergeDropsCoverFromWholesaleCopiedRecord(t *testing.T) {
	curRec := map[string]any{"id": "y", "path": "/music/b/01.flac", "cover_embedded": "BASE64DATA", "edited_at": 100}
	nextRec := map[string]any{"id": "y", "path": "/music/b/01.flac"}
	cur := map[string]any{"tracks": map[string]any{"y": curRec}}
	next := map[string]any{"tracks": map[string]any{"y": nextRec}}

	mergeScanForTest(cur, next, 50, nil, nil)

	if _, has := curRec["cover_embedded"]; !has {
		t.Fatal("当前库对象不能被合并过程改动")
	}
	nt, _ := next["tracks"].(map[string]any)["y"].(map[string]any)
	if nt == nil {
		t.Fatal("改写过的曲目应保留在当前结果里")
	}
	if _, has := nt["cover_embedded"]; has {
		t.Fatal("整份复制的记录也必须去掉 cover_embedded")
	}
}

// 回归：任务 summary 只带前 200 条跳过目录，完整清单按任务 id 保存，
// 不能跟着 summary 一起截断，也不能把调用方的切片直接存进去（scan 结果复用）。
// 按任务 id 保存还保证手动扫描的清单不会被随后的自动任务覆盖。
func TestScanDiagKeepsFullSkippedList(t *testing.T) {
	SaveScanDiag("job-manual", "第一次扫描", []string{"/music/a", "/music/b"}, []string{"/music/empty"}, nil)
	diag := LastScanDiag("job-manual")
	if diag == nil || diag.Title != "第一次扫描" || len(diag.Skipped) != 2 || len(diag.EmptyRoots) != 1 {
		t.Fatalf("诊断快照内容不正确：%+v", diag)
	}

	skipped := make([]string, 0, 500)
	for i := 0; i < 500; i++ {
		skipped = append(skipped, "/music/broken/"+strconv.Itoa(i))
	}
	SaveScanDiag("job-manual", "第一次扫描", skipped, nil, []string{"/music/gone"})
	// 快照必须是副本：调用方改写原切片不能污染已保存的清单。
	skipped[0] = "/music/changed"

	diag = LastScanDiag("job-manual")
	if diag.Title != "第一次扫描" || len(diag.Skipped) != 500 {
		t.Fatalf("同一任务的快照应覆盖为最新一次且保留全量：%+v", diag)
	}
	if diag.Skipped[0] != "/music/broken/0" {
		t.Fatalf("快照不能共享调用方切片：%q", diag.Skipped[0])
	}
	// 返回的副本同样不能被调用方改写后影响下一次读取。
	diag.Skipped[0] = "/music/mutated"
	if again := LastScanDiag("job-manual"); again.Skipped[0] != "/music/broken/0" {
		t.Fatalf("返回的清单必须是副本：%q", again.Skipped[0])
	}

	// 自动任务写自己的诊断，不能覆盖手动扫描那一份。
	SaveScanDiag("job-auto", "自动整理", []string{"/music/auto-skip"}, nil, nil)
	if got := LastScanDiag("job-manual"); got == nil || got.Title != "第一次扫描" || len(got.Skipped) != 500 {
		t.Fatalf("自动任务不应覆盖手动扫描的清单：%+v", got)
	}
	if got := LastScanDiag("job-auto"); got == nil || got.Skipped[0] != "/music/auto-skip" {
		t.Fatalf("自动任务应能取到自己的清单：%+v", got)
	}
	if LastScanDiag("job-missing") != nil {
		t.Fatal("未知任务不应返回别人的诊断")
	}
	if LastScanDiag("") != nil {
		t.Fatal("空任务 id 不应返回任何诊断")
	}

	// 同一任务重复写入不能把自己的快照挤掉：order 里出现重复 id 时，
	// 淘汰逻辑会 delete 掉仍在保留窗口内的最新快照。
	for i := 0; i < scanDiagKeep+5; i++ {
		SaveScanDiag("job-repeat", "重复写入", []string{"/music/r"}, nil, nil)
	}
	if got := LastScanDiag("job-repeat"); got == nil || got.Title != "重复写入" {
		t.Fatalf("重复写入的任务不应被自己的旧记录挤掉：%+v", got)
	}
	// 超出保留上限时淘汰最旧的任务，最新的必须还在。
	for i := 0; i < scanDiagKeep+10; i++ {
		SaveScanDiag("job-evict-"+strconv.Itoa(i), "旧任务", nil, nil, nil)
	}
	if LastScanDiag("job-evict-0") != nil {
		t.Fatal("超过保留上限的最旧任务应被淘汰")
	}
	if LastScanDiag("job-evict-"+strconv.Itoa(scanDiagKeep+9)) == nil {
		t.Fatal("最新任务必须保留在窗口内")
	}
}
