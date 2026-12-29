package scan

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

// wireScanHooks 注入生产环境由 main 提供的回调。缺省时扫描包不会反向依赖
// fix/match/store，但测试直接调用 ScanLibraryIn 必须自己补最小实现。
func wireScanHooks(t *testing.T) {
	t.Helper()
	oldLog, oldClone, oldManual := Logf, CloneObj, ApplyManual
	oldManualOf := ManualOf
	oldVerdict, oldCompare, oldTracks, oldMeta := ApplyVerdict, ApplyCompare, TrackList, LoadAlbumMeta
	t.Cleanup(func() {
		Logf, CloneObj, ApplyManual = oldLog, oldClone, oldManual
		ManualOf = oldManualOf
		ApplyVerdict, ApplyCompare, TrackList, LoadAlbumMeta = oldVerdict, oldCompare, oldTracks, oldMeta
	})
	Logf = func(level, msg string) { t.Logf("[%s] %s", level, msg) }
	CloneObj = func(src map[string]any) map[string]any { return core.CloneObj(src) }
	ManualOf = func(rec map[string]any) map[string]any { return nil }
	ApplyManual = func(rec map[string]any, manual, recManual map[string]any) map[string]any { return rec }
	ApplyVerdict = func(rec map[string]any, rules string) bool { return false }
	ApplyCompare = func(rec map[string]any, rules string) bool { return false }
	TrackList = func() []map[string]any { return nil }
	LoadAlbumMeta = func() map[string]any { return map[string]any{} }
}

func writeFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestScanLibraryInTempDir(t *testing.T) {
	wireScanHooks(t)
	root := t.TempDir()
	album := filepath.Join(root, "周杰伦", "七里香")
	writeFile(t, filepath.Join(album, "01 - 晴天.flac"), "")
	writeFile(t, filepath.Join(album, "01 - 晴天.lrc"), "[00:01.00]第一句\n[00:02.00]第二句\n[00:03.00]第三句")
	writeFile(t, filepath.Join(album, "02 - 七里香.flac"), "")
	writeFile(t, filepath.Join(root, "孤儿.lrc"), "[00:01.00]无人认领")

	res := ScanLibraryIn(Config{}, nil, true, []string{root}, nil, nil)
	if len(res.Tracks) != 2 {
		t.Fatalf("曲目数=%d，应为 2；stats=%v", len(res.Tracks), res.Stats)
	}
	if res.Stats["audio"] != 2 || res.Stats["lrc"] != 2 || res.Stats["paired"] != 1 || res.Stats["missing"] != 1 {
		t.Fatalf("统计不符: %v", res.Stats)
	}
	if len(res.Orphans) != 1 || filepath.Base(res.Orphans[0]) != "孤儿.lrc" {
		t.Fatalf("孤儿歌词=%v", res.Orphans)
	}
	if len(res.BadRoots) != 0 || res.Stopped {
		t.Fatalf("不应有坏根或停止: bad=%v stopped=%v", res.BadRoots, res.Stopped)
	}
	var paired int
	for _, tr := range model.TracksToObj(res.Tracks) {
		if tr["lrc_path"] != "" {
			paired++
			if got := tr["lrc_name"]; got != "01 - 晴天.lrc" {
				t.Fatalf("配对文件名=%v", got)
			}
		}
	}
	if paired != 1 {
		t.Fatalf("配对曲目=%d", paired)
	}
}

func TestAudioReadFailedUsesKeyPresence(t *testing.T) {
	if !AudioReadFailed(map[string]any{audioReadErrorKey: ""}) {
		t.Fatal("空错误消息也必须算读音频失败，不能按字符串非空判断")
	}
	if AudioReadFailed(map[string]any{}) {
		t.Fatal("没有标记的记录不应算失败")
	}
}

func TestFullScanUnreadableAudioKeepsOldMetadata(t *testing.T) {
	wireScanHooks(t)
	dir := t.TempDir()
	audio := filepath.Join(dir, "坏文件.flac")
	if err := os.WriteFile(audio, []byte("not a flac"), 0o644); err != nil {
		t.Fatal(err)
	}
	old := map[string]any{
		"id":       TrackID(audio),
		"path":     audio,
		"title":    "旧标题",
		"artist":   "旧歌手",
		"album":    "旧专辑",
		"duration": float64(180),
		// 旧封面已经被用户删除：读音频失败时不能继续保留这个 404 路径。
		"cover_embedded_path": filepath.Join(dir, "gone.jpg"),
		"cover_hash":          "deadbeefdeadbeef",
		// 旧记录里的另一种读失败 issue 不能和本次 audio_read_failed 并存。
		"issues": []interface{}{map[string]interface{}{
			"code": "ext_format_mismatch", "level": "warn", "detail": "旧扩展名不匹配",
		}},
	}
	prev := map[string]any{"tracks": map[string]any{TrackID(audio): old}}
	res := ScanLibraryIn(Config{}, prevLib(prev), true, []string{dir}, nil, nil)
	if len(res.Tracks) != 1 {
		t.Fatalf("应只有一条曲目记录，实际 %d", len(res.Tracks))
	}
	for _, k := range []string{"title", "artist", "album", "duration"} {
		if model.TracksToObj(res.Tracks)[0][k] != old[k] {
			t.Fatalf("全库扫描读音频失败后 %s 被兜底值覆盖：got %v want %v", k, model.TracksToObj(res.Tracks)[0][k], old[k])
		}
	}
	if _, ok := model.TracksToObj(res.Tracks)[0]["cover_embedded_path"]; ok {
		t.Fatalf("旧封面已不存在时仍保留了 404 的 cover_embedded_path：%v", model.TracksToObj(res.Tracks)[0]["cover_embedded_path"])
	}
	if _, ok := model.TracksToObj(res.Tracks)[0]["cover_hash"]; ok {
		t.Fatalf("旧封面失效后仍保留了 cover_hash：%v", model.TracksToObj(res.Tracks)[0]["cover_hash"])
	}
	gotRead, gotMismatch := false, false
	for _, is := range IssueList(model.TracksToObj(res.Tracks)[0]) {
		switch core.Str(is["code"]) {
		case "audio_read_failed":
			gotRead = true
		case "ext_format_mismatch":
			gotMismatch = true
		}
	}
	if !gotRead || gotMismatch {
		t.Fatalf("应只保留本次 audio_read_failed，不能残留旧的 ext_format_mismatch：issues=%v",
			IssueList(model.TracksToObj(res.Tracks)[0]))
	}
}

func TestScanLibraryDedupesNestedRoots(t *testing.T) {
	wireScanHooks(t)
	root := t.TempDir()
	sub := filepath.Join(root, "album")
	writeFile(t, filepath.Join(sub, "01.flac"), "")

	// 配置里父根和子根都出现时，只应扫描父根一次；否则同一文件会被
	// 产生两条同 ID/同路径的记录，统计与删除范围都会翻倍。
	res := ScanLibraryIn(Config{}, nil, true, []string{sub, root}, nil, nil)
	if len(res.Tracks) != 1 {
		t.Fatalf("嵌套根应只产生一条记录，实际 %d；stats=%v", len(res.Tracks), res.Stats)
	}
	if len(res.BadRoots) != 0 {
		t.Fatalf("嵌套根不应被判坏根：%v", res.BadRoots)
	}
}

// 父根排除了某个子目录，但用户又把该子目录单独配置为音乐根时，显式
// music_dirs 必须优先：子根要自己作为遍历根，不能因父根的 exclude 被吞掉。
func TestScanExplicitExcludedChildRootStillScanned(t *testing.T) {
	wireScanHooks(t)
	root := t.TempDir()
	sub := filepath.Join(root, "excluded")
	writeFile(t, filepath.Join(sub, "01.flac"), "")
	cfg := testScanConfig(map[string]any{
		"music_dirs":   []interface{}{root, sub},
		"exclude_dirs": []interface{}{"excluded"},
	})
	res := ScanLibraryIn(cfg, nil, true, []string{root, sub}, nil, nil)
	if len(res.Tracks) != 1 {
		t.Fatalf("显式排除子根应仍被扫描，实际 %d 首；bad=%v", len(res.Tracks), res.BadRoots)
	}
	if len(res.BadRoots) != 0 {
		t.Fatalf("显式排除子根不应被判坏根：%v", res.BadRoots)
	}
}

// 解析器/合并阶段 panic 不等于文件已删除：有旧记录时必须保留旧元数据，
// 并清掉已经不存在的旧封面引用，不能把整条记录当成删除。
func TestScanPanicKeepsOldRecordAndDropsInvalidCover(t *testing.T) {
	wireScanHooks(t)
	ApplyVerdict = func(rec map[string]any, rules string) bool {
		panic("test inspect panic")
	}
	dir := t.TempDir()
	audio := filepath.Join(dir, "panic.flac")
	if err := os.WriteFile(audio, []byte("not a flac"), 0o644); err != nil {
		t.Fatal(err)
	}
	old := map[string]any{
		"id":                  TrackID(audio),
		"path":                audio,
		"title":               "旧标题",
		"artist":              "旧歌手",
		"verify":              "old-verdict",
		"cover_embedded_path": filepath.Join(dir, "gone.jpg"),
		"cover_hash":          "deadbeefdeadbeef",
	}
	prev := map[string]any{"tracks": map[string]any{TrackID(audio): old}}
	res := ScanLibraryIn(Config{}, prevLib(prev), true, []string{dir}, nil, nil)
	if len(res.Tracks) != 1 {
		t.Fatalf("panic 后应保留旧记录，实际 %d 条", len(res.Tracks))
	}
	if model.TracksToObj(res.Tracks)[0]["title"] != old["title"] || model.TracksToObj(res.Tracks)[0]["artist"] != old["artist"] {
		t.Fatalf("panic 后旧元数据被覆盖：%v", model.TracksToObj(res.Tracks)[0])
	}
	if _, ok := model.TracksToObj(res.Tracks)[0]["cover_embedded_path"]; ok {
		t.Fatalf("panic 兜底仍保留失效封面路径：%v", model.TracksToObj(res.Tracks)[0]["cover_embedded_path"])
	}
	if _, ok := model.TracksToObj(res.Tracks)[0]["cover_hash"]; ok {
		t.Fatalf("panic 兜底仍保留失效 cover_hash：%v", model.TracksToObj(res.Tracks)[0]["cover_hash"])
	}
}

// 旧库把曲目记在软链别名路径下时，扫描改用主路径的新 ID；人工标记、核对
// 结论和刮削基线必须跟着迁过去，不能随别名旧记录一起丢掉。
func TestScanCarriesLegacyAliasRecordState(t *testing.T) {
	wireScanHooks(t)
	base := t.TempDir()
	realRoot := filepath.Join(base, "pool", "music")
	audio := filepath.Join(realRoot, "01.flac")
	writeFile(t, audio, "")
	link := filepath.Join(base, "music-link")
	if err := os.Symlink(realRoot, link); err != nil {
		t.Skipf("当前系统不允许创建软链: %v", err)
	}
	cfg := testScanConfig(map[string]any{"music_dirs": []interface{}{realRoot, link}})
	oldID := TrackID(filepath.Join(link, "01.flac"))
	old := map[string]any{
		"id":        oldID,
		"path":      filepath.Join(link, "01.flac"),
		"verify":    map[string]any{"status": "ok"},
		"perfect":   true,
		"edited_at": 123,
		"auto_try":  2,
	}
	prev := map[string]any{"tracks": map[string]any{oldID: old}}
	res := ScanLibraryIn(cfg, prevLib(prev), true, []string{realRoot}, nil, nil)
	if len(res.Tracks) != 1 {
		t.Fatalf("应只有一条记录，实际 %d", len(res.Tracks))
	}
	got := model.TracksToObj(res.Tracks)[0]
	newID := TrackID(audio)
	if core.Str(got["id"]) != newID || filepath.Clean(core.Str(got["path"])) != filepath.Clean(audio) {
		t.Fatalf("记录应改用主路径及其 ID：id=%s path=%s", core.Str(got["id"]), core.Str(got["path"]))
	}
	if b, _ := got["perfect"].(bool); !b {
		t.Fatal("人工标记 perfect 没有迁移到新记录")
	}
	if core.NumOr(got["edited_at"], 0) != 123 || core.NumOr(got["auto_try"], 0) != 2 {
		t.Fatalf("编辑时间/刮削计数没有迁移：%v / %v", got["edited_at"], got["auto_try"])
	}
	if v, _ := got["verify"].(map[string]any); v == nil || core.Str(v["status"]) != "ok" {
		t.Fatalf("核对结论没有迁移到新记录：%v", got["verify"])
	}
	if res.AliasCarried[newID] != oldID {
		t.Fatalf("应登记别名迁移 %s -> %s，实际 %v", oldID, newID, res.AliasCarried)
	}
}

func TestScanLibraryDedupesSymlinkAliasRoot(t *testing.T) {
	wireScanHooks(t)
	base := t.TempDir()
	realRoot := filepath.Join(base, "pool", "music")
	album := filepath.Join(realRoot, "album")
	writeFile(t, filepath.Join(album, "01.flac"), "")
	logical := filepath.Join(base, "music-link")
	if err := os.Symlink(realRoot, logical); err != nil {
		t.Skipf("当前系统不允许创建软链: %v", err)
	}
	res := ScanLibraryIn(Config{}, nil, true, []string{realRoot, logical}, nil, nil)
	if len(res.Tracks) != 1 {
		t.Fatalf("同一真实根经直接路径和软链别名扫描应只产生一条记录，实际 %d", len(res.Tracks))
	}
	if len(res.BadRoots) != 0 {
		t.Fatalf("软链别名不应被判坏根：%v", res.BadRoots)
	}
}

func TestEmbeddedCoverMemoRejectsDeletedFile(t *testing.T) {
	root := t.TempDir()
	audio := filepath.Join(root, "a.flac")
	writeFile(t, audio, "not-audio")
	st, err := os.Stat(audio)
	if err != nil {
		t.Fatal(err)
	}
	statKey := audio + "\x00" + strconv.FormatInt(st.ModTime().UnixNano(), 10)
	stale := filepath.Join(root, "deleted.jpg")
	embeddedCoverMemo.Store(statKey, stale)
	t.Cleanup(CoverExistsClear)

	// 无效音频不会生成新封面，关键是绝不能直接返回 memo 里的已删除路径。
	if got := ensureEmbeddedCoverFromAudio(map[string]any{"path": audio}); got == stale {
		t.Fatal("memo 中的文件已删除时不得继续返回旧路径")
	}
	embeddedCoverMemo.Store("memo-key", "memo-value")
	CoverExistsClear()
	if _, ok := embeddedCoverMemo.Load("memo-key"); ok {
		t.Fatal("CoverExistsClear 应同时清空 embeddedCoverMemo")
	}
}

func TestScanLibraryInBadRootAndCancel(t *testing.T) {
	wireScanHooks(t)
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a.flac"), "")
	missing := filepath.Join(root, "not-exist")
	res := ScanLibraryIn(Config{}, nil, true, []string{missing, root}, nil, nil)
	if len(res.BadRoots) != 1 || res.BadRoots[0] != missing {
		t.Fatalf("坏根=%v", res.BadRoots)
	}
	if len(res.Tracks) != 1 {
		t.Fatalf("坏根不应阻止其它目录扫描: %d", len(res.Tracks))
	}

	res = ScanLibraryIn(Config{}, nil, true, []string{root}, nil, func() bool { return true })
	if !res.Stopped || len(res.Tracks) != 0 {
		t.Fatalf("应停止且无结果: stopped=%v tracks=%d", res.Stopped, len(res.Tracks))
	}
}
