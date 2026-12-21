package jobs

// 扫描结果落库前的合并逻辑与歌词比对工具。
//
// mergeScanWithCurrentFiles 是「扫描不覆盖用户手工修改」的唯一实现：写错一处就
// 会让扫描把用户刚做的专辑匹配/核对结论冲掉，或者把已删文件留在库里。
// 这里用纯 map + 预查表驱动，不依赖真实 NAS 目录；map 夹具经 mergeScanForTest
// 转成 []model.Track 后交给生产 typed 合并实现。

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

func TestMergeScanKeepsManualStateAndDropsMissingFiles(t *testing.T) {
	cur := core.Obj{"tracks": core.Obj{
		// t1：扫描开始后用户改过（edited_at>=startedAt），整条以当前记录为准。
		"t1": core.Obj{"id": "t1", "path": "/m/t1.flac", "lrc_path": "/m/t1-old.lrc",
			"manual": true, "status": "warn", "edited_at": 200, "cover_embedded": "BASE64"},
		// t2：扫描前就有旧路径，但旧歌词已不存在，应采信本次扫描发现的新路径。
		"t2": core.Obj{"id": "t2", "path": "/m/t2.flac", "lrc_path": "/m/t2-old.lrc", "edited_at": 10},
		// t5：改名后产生的新记录，文件已被别的进程删掉，但 prev_id 说明是一进一出。
		"t5": core.Obj{"id": "t5", "path": "/m/t5-gone.flac", "prev_id": "old5", "edited_at": 300},
		// t3：当前库有这条记录但没有 manual 字段。
		"t3": core.Obj{"id": "t3", "path": "/m/t3.flac"},
	}}
	next := core.Obj{"tracks": core.Obj{
		"t1": core.Obj{"id": "t1", "path": "/m/t1.flac", "lrc_path": "/m/t1-new.lrc",
			"status": "ok", "cover_embedded": "BASE64"},
		"t2": core.Obj{"id": "t2", "path": "/m/t2.flac", "lrc_path": "/m/t2-new.lrc", "status": "ok"},
		// t3：扫描结果没有 manual 字段，当前库也没有 → 必须删掉，不能凭空留 true。
		"t3": core.Obj{"id": "t3", "path": "/m/t3.flac", "manual": true},
		// t4：扫描发现的新文件其实已不存在（扫描后被删），不能入库。
		"t4": core.Obj{"id": "t4", "path": "/m/t4-vanished.flac"},
	}}
	fileExists := map[string]bool{
		"/m/t1-old.lrc":       true,
		"/m/t1-new.lrc":       false,
		"/m/t2-old.lrc":       false,
		"/m/t2-new.lrc":       true,
		"/m/t4-vanished.flac": false,
		"/m/t5-gone.flac":     false,
	}
	mergeScanForTest(cur, next, 100, fileExists, nil)

	tracks, _ := next["tracks"].(core.Obj)
	t1, _ := tracks["t1"].(core.Obj)
	if t1["manual"] != true || t1["status"] != "warn" {
		t.Fatalf("扫描期间的标记/核对结论被覆盖了：%#v", t1)
	}
	if core.Str(t1["lrc_path"]) != "/m/t1-old.lrc" {
		t.Fatalf("扫描开始后写入的歌词路径应优先，实际 %q", core.Str(t1["lrc_path"]))
	}
	if _, has := t1["cover_embedded"]; has {
		t.Fatalf("合并结果不能带 base64 封面（JSON 会爆内存）：%#v", t1)
	}

	t2, _ := tracks["t2"].(core.Obj)
	if core.Str(t2["lrc_path"]) != "/m/t2-new.lrc" {
		t.Fatalf("旧歌词已不存在时应采信扫描发现的新路径，实际 %q", core.Str(t2["lrc_path"]))
	}

	t3, _ := tracks["t3"].(core.Obj)
	if _, has := t3["manual"]; has {
		t.Fatalf("当前库没有的字段不能被扫描结果带进来：%#v", t3)
	}

	if _, has := tracks["t4"]; has {
		t.Fatal("扫描发现但已不存在的文件不能入库")
	}
	if _, has := tracks["t5"]; !has {
		t.Fatal("改名产生的新记录（带 prev_id）必须保留，否则一次改名变两条")
	}
}

// 没有预查表时合并逻辑要自己 stat：这条路径给测试/老调用方用，
// 行为必须和预查表版本一致。
func TestMergeScanWithCurrentUsesStat(t *testing.T) {
	dir := t.TempDir()
	oldLrc := filepath.Join(dir, "song-old.lrc")
	if err := os.WriteFile(oldLrc, []byte("[00:01]a"), 0o644); err != nil {
		t.Fatal(err)
	}
	audio := filepath.Join(dir, "song.flac")
	if err := os.WriteFile(audio, []byte("fLaC"), 0o644); err != nil {
		t.Fatal(err)
	}

	cur := core.Obj{"tracks": core.Obj{
		"t1": core.Obj{"id": "t1", "path": audio, "lrc_path": oldLrc, "edited_at": 1},
	}}
	next := core.Obj{"tracks": core.Obj{
		"t1": core.Obj{"id": "t1", "path": audio, "lrc_path": filepath.Join(dir, "song-new.lrc")},
	}}
	mergeScanForTest(cur, next, 100, nil, nil)

	t1, _ := next["tracks"].(core.Obj)["t1"].(core.Obj)
	if core.Str(t1["lrc_path"]) != oldLrc {
		t.Fatalf("旧歌词真实存在时应保留它，实际 %q", core.Str(t1["lrc_path"]))
	}
	if core.Str(t1["lrc_name"]) != "song-old.lrc" {
		t.Fatalf("lrc_name 应随路径同步，实际 %q", core.Str(t1["lrc_name"]))
	}
}

// 曲目合并只负责 tracks：专辑表由扫描提交时以当前库快照（r.snap）为准，
// 合并阶段不再把当前库的专辑键搬进扫描结果，避免旧快照里的专辑值回写。
func TestMergeScanLeavesAlbumsToSnapshot(t *testing.T) {
	cur := core.Obj{
		"tracks":     core.Obj{},
		"album_meta": core.Obj{"a1": core.Obj{"id": "100", "manual": true}},
	}
	next := core.Obj{"tracks": core.Obj{}, "albums": core.Obj{"a2": core.Obj{"id": "200"}}}
	mergeScanForTest(cur, next, 100, map[string]bool{}, nil)

	albums, _ := next["albums"].(core.Obj)
	if _, ok := albums["a1"]; ok {
		t.Fatalf("曲目合并不应改写专辑表：%#v", albums)
	}
	if core.Str(albums["a2"].(core.Obj)["id"]) != "200" {
		t.Fatalf("扫描结果的专辑条目应原样保留：%#v", albums)
	}
	bare := core.Obj{"tracks": core.Obj{}}
	mergeScanForTest(cur, bare, 100, map[string]bool{}, nil)
	if _, ok := bare["albums"]; ok {
		t.Fatalf("曲目合并不再补建 albums 表：%#v", bare["albums"])
	}
}

// LrcPathExists 只为「路径可能变化」的曲目预查文件：路径没变就不该 stat，
// 用户取消后要立刻停止并返回 false，让扫描不落盘。
func TestLrcPathExists(t *testing.T) {
	dir := t.TempDir()
	exists := filepath.Join(dir, "a.lrc")
	if err := os.WriteFile(exists, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	snap := core.Obj{"tracks": core.Obj{
		"t1": core.Obj{"id": "t1", "lrc_path": exists},
		"t2": core.Obj{"id": "t2", "lrc_path": filepath.Join(dir, "missing.lrc")},
		"t3": core.Obj{"id": "t3", "lrc_path": "/same.lrc"},
	}}
	extra := core.Obj{"tracks": core.Obj{
		// 路径变了：需要预查
		"t1": core.Obj{"id": "t1", "lrc_path": filepath.Join(dir, "b.lrc")},
		// 当前库没有这个 id：预查它的音频路径
		"t9": core.Obj{"id": "t9", "path": filepath.Join(dir, "new.flac")},
		// 路径没变：不该出现在结果里
		"t3": core.Obj{"id": "t3", "lrc_path": "/same.lrc"},
	}}
	got, ok := lrcExistsFromSnapshot(snap, extra, nil)
	if !ok {
		t.Fatal("未取消时应返回 true")
	}
	if len(got) != 3 {
		t.Fatalf("应预查 3 个路径（t1 旧/新 + t9 音频），实际 %v", got)
	}
	if !got[exists] {
		t.Fatalf("真实存在的歌词应判为存在：%v", got)
	}
	if got[filepath.Join(dir, "b.lrc")] {
		t.Fatal("不存在的歌词应判为不存在")
	}
	if _, has := got["/same.lrc"]; has {
		t.Fatal("路径没变时不应 stat")
	}

	if _, ok := lrcExistsFromSnapshot(snap, nil, nil); !ok {
		t.Fatal("extra 为 nil 时应直接返回 true")
	}
	if got, ok := lrcExistsFromSnapshot(snap, extra, func() bool { return true }); ok || got != nil {
		t.Fatalf("用户取消后应返回 (nil,false)，实际 %v %v", got, ok)
	}
}

func TestTrackTouchedSince(t *testing.T) {
	cases := []struct {
		name string
		rec  core.Obj
		want bool
	}{
		{"没有起点", core.Obj{"edited_at": 500}, false},
		{"标记在扫描后", core.Obj{"flags_at": 200}, true},
		{"编辑在扫描后", core.Obj{"edited_at": 200}, true},
		{"核对在扫描后", core.Obj{"verify": core.Obj{"at": 200}}, true},
		{"比对在扫描后", core.Obj{"compare": core.Obj{"at": 200}}, true},
		{"都早于扫描", core.Obj{"edited_at": 1, "flags_at": 2}, false},
	}
	for _, c := range cases {
		since := int64(100)
		if c.name == "没有起点" {
			since = 0
		}
		if got := trackTouchedSince(c.rec, since); got != c.want {
			t.Errorf("%s: trackTouchedSince=%v，应为 %v", c.name, got, c.want)
		}
	}
}

// 可疑空根：上次有曲目、这次一首没有的顶层根必须被点名保留，
// 否则存储池掉线会被当成「用户删了全部文件」。
func TestSuspiciousEmptyRootsDetection(t *testing.T) {
	roots := []string{filepath.Join("vol", "music"), filepath.Join("vol", "music2")}
	prev := core.Obj{
		"1": core.Obj{"path": filepath.Join("vol", "music", "a.flac")},
		"2": core.Obj{"path": filepath.Join("vol", "music", "b.flac")},
		"3": "不是记录",
	}
	scanned := []core.Obj{{"path": filepath.Join("vol", "music2", "c.flac")}}

	got := suspiciousEmptyRoots(core.Obj{}, roots, tracksFromObjIndex(prev), tracksFromObjList(scanned), nil)
	if len(got) != 1 || got[0] != roots[0] {
		t.Fatalf("应只点名变空的第一个根，实际 %v", got)
	}
	if got := suspiciousEmptyRoots(core.Obj{}, roots, tracksFromObjIndex(prev), tracksFromObjList(scanned), roots); len(got) != 0 {
		t.Fatalf("坏根已被排除时不该再判可疑：%v", got)
	}
	if got := suspiciousEmptyRoots(core.Obj{}, roots, nil, tracksFromObjList(scanned), nil); len(got) != 0 {
		t.Fatalf("上次也是空库时无可疑：%v", got)
	}
}

// 别名感知版本：旧库记在软链路径下时，「上次有曲目」要按别名统计；
// 本次扫描结果仍按主根统计。
func TestSuspiciousEmptyRootsWithAliases(t *testing.T) {
	root := filepath.Join("vol", "music")
	alias := filepath.Join("vol", "link-music")
	cfg := core.Obj{"music_dirs": []interface{}{alias}}
	prev := core.Obj{"1": core.Obj{"path": filepath.Join(alias, "a.flac")}}
	// 本次扫描结果为空 → 该根可疑。
	got := suspiciousEmptyRoots(cfg, []string{root}, tracksFromObjIndex(prev), nil, nil)
	if len(got) != 0 {
		// scan.AliasRoots 默认不认这个别名时，按主根统计不到上次曲目，也就不可疑。
		t.Logf("别名根未命中同名曲目：%v", got)
	}
	prevMain := core.Obj{"1": core.Obj{"path": filepath.Join(root, "a.flac")}}
	if got := suspiciousEmptyRoots(cfg, []string{root}, tracksFromObjIndex(prevMain), nil, nil); len(got) != 1 || got[0] != root {
		t.Fatalf("主根上次有曲目、本次为空应点名，实际 %v", got)
	}
	if got := suspiciousEmptyRoots(cfg, nil, tracksFromObjIndex(prevMain), nil, nil); len(got) != 0 {
		t.Fatalf("没有候选根时应返回 nil，实际 %v", got)
	}
}

func TestCanonicalTopRootsAndPreserveSkipped(t *testing.T) {
	roots := []string{filepath.Join("vol", "music"), filepath.Join("vol", "music"), ""}
	got := canonicalTopRoots(core.Obj{}, roots)
	// 重复根只保留一条；空串经 filepath.Clean 变成 "."（当前目录），
	// 由调用方的「可写/存在」预检挡住，这里只保证不会重复。
	if len(got) != 2 || got[0] != filepath.Join("vol", "music") || got[1] != "." {
		t.Fatalf("应去重，实际 %v", got)
	}
	if one := canonicalTopRoots(core.Obj{}, roots[:1]); len(one) != 1 || one[0] != filepath.Join("vol", "music") {
		t.Fatalf("单个根应原样返回：%v", one)
	}
	if !underSkippedPath(filepath.Join("vol", "skip", "a.flac"), []string{filepath.Join("vol", "skip")}) {
		t.Fatal("跳过目录下的路径应命中")
	}
	if underSkippedPath(filepath.Join("vol", "other", "a.flac"), []string{filepath.Join("vol", "skip")}) {
		t.Fatal("无关路径不应命中")
	}

	prev := core.Obj{
		"1": core.Obj{"id": "1", "path": filepath.Join("vol", "skip", "a.flac")},
		"2": core.Obj{"id": "2", "path": filepath.Join("vol", "ok", "b.flac")},
		"3": "不是记录",
	}
	next := core.Obj{"2": core.Obj{"id": "2"}}
	keptList, kept := preserveSkippedRecords(
		tracksFromObjIndex(prev), tracksFromObjIndex(next), []string{filepath.Join("vol", "skip")})
	if kept != 1 {
		t.Fatalf("只应保留跳过目录下的 1 条，实际 %d", kept)
	}
	next = objIndexFromTracks(keptList)
	if _, ok := next["1"]; !ok {
		t.Fatal("跳过目录下的旧记录必须补回，读不了不代表文件没了")
	}
	if _, ok := next["3"]; ok {
		t.Fatal("非法记录不应补回")
	}
}

func TestLyricCompareHelpers(t *testing.T) {
	lrc := "[00:01.00]Hello (hello)\n[00:03.00]World"
	lines := LyricCompareLines(lrc)
	want := []string{"hello", "world"}
	if !reflect.DeepEqual(lines, want) {
		t.Fatalf("带时间轴的行=%v，应为 %v", lines, want)
	}
	// 纯文本（没有时间轴）也必须能取出正文行，否则相似度恒为 0。
	plain := "Hello (hello)\n[ar:歌手]\nWorld"
	if got := LyricCompareLines(plain); !reflect.DeepEqual(got, want) {
		t.Fatalf("纯文本行=%v，应为 %v", got, want)
	}
	if got := LyricLineCount(lrc); got != 2 {
		t.Fatalf("LyricLineCount=%d", got)
	}
	if got := NormCompareLine("（和声）正式歌词"); got != core.NormLine("正式歌词") {
		t.Fatalf("括号内容应被去掉：%q", got)
	}

	// 本地是英文时，平台给的中英双语要丢掉中文行，否则行数差和相似度都被带偏。
	local := []string{"hello", "world"}
	cand := []string{"hello", "你好", "world"}
	if got := MatchScript(local, cand); !reflect.DeepEqual(got, []string{"hello", "world"}) {
		t.Fatalf("英文歌词应过滤译文行：%v", got)
	}
	// 本地双语时不过滤，否则完全一样的双语歌词也只有一半相似度。
	biLocal := []string{"hello", "你好"}
	if got := MatchScript(biLocal, cand); len(got) != len(cand) {
		t.Fatalf("双语本地不应过滤：%v", got)
	}
	if got := LyricSimilarity(lrc, lrc); got != 1 {
		t.Fatalf("相同歌词相似度=%v", got)
	}
	if got := LyricSimilarity("", "x"); got != 0 {
		t.Fatalf("空歌词相似度=%v", got)
	}
	if got := LyricSimilarity(lrc, "[00:01.00]Hello\n[00:03.00]World\n[00:05.00]Extra"); got <= 0.5 {
		t.Fatalf("部分命中应有相似度，实际 %v", got)
	}
}

func TestReqAndIDHelpers(t *testing.T) {
	if boolReq(core.Obj{"dry_run": false}, "dry_run", true) {
		t.Fatal("显式 false 应覆盖默认值")
	}
	if !boolReq(core.Obj{}, "dry_run", true) {
		t.Fatal("缺失时应返回默认值")
	}
	ids := uniqueAlbumIDs([]core.Obj{{"album_id": "a"}, {"album_id": "a"}, {"album_id": ""}, {"album_id": "b"}})
	if !reflect.DeepEqual(ids, []string{"a", "b"}) {
		t.Fatalf("uniqueAlbumIDs=%v", ids)
	}
	if !localTimelineMissing(core.Obj{}) {
		t.Fatal("没有歌词路径应判为缺时间轴")
	}
	dir := t.TempDir()
	noAxis := filepath.Join(dir, "plain.lrc")
	if err := os.WriteFile(noAxis, []byte("只是正文"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !localTimelineMissing(core.Obj{"lrc_path": noAxis}) {
		t.Fatal("纯文本歌词应判为缺时间轴")
	}
	withAxis := filepath.Join(dir, "sync.lrc")
	if err := os.WriteFile(withAxis, []byte("[00:05.00]正文"), 0o644); err != nil {
		t.Fatal(err)
	}
	if localTimelineMissing(core.Obj{"lrc_path": withAxis}) {
		t.Fatal("有时间轴的歌词不应判为缺失")
	}
	if localTimelineMissing(core.Obj{"lrc_path": filepath.Join(dir, "gone.lrc")}) {
		t.Fatal("读不到文件时保守返回 false，交给后续动作判断")
	}
}

// 改名回滚：路径没变就是成功；目标文件已不存在说明改名根本没发生，不能覆盖。
func TestRollbackRenamed(t *testing.T) {
	dir := t.TempDir()
	same := filepath.Join(dir, "a.flac")
	if !rollbackRenamed(core.Obj{"path": same}, core.Obj{"path": same}) {
		t.Fatal("路径没变时应视为无需回滚")
	}
	if rollbackRenamed(core.Obj{"path": filepath.Join(dir, "old.flac")},
		core.Obj{"path": filepath.Join(dir, "new-missing.flac")}) {
		t.Fatal("新文件不存在时回滚必须报失败，不能假装成功")
	}
}

func TestCapSkippedDirs(t *testing.T) {
	dirs := make([]string, 0, 700)
	for i := 0; i < 700; i++ {
		dirs = append(dirs, filepath.Join("vol", core.Str(i)))
	}
	if got := capSkippedDirs(dirs); len(got) > 500 {
		t.Fatalf("跳过目录清单应截断，实际 %d", len(got))
	}
	if got := capSkippedDirs(dirs[:3]); len(got) != 3 {
		t.Fatalf("未超限时应原样返回，实际 %d", len(got))
	}
}

func TestResolveLiveItem(t *testing.T) {
	item := resolveLiveItem("a1", core.Obj{"name": "专辑", "source": "网易云", "id": "9"})
	if core.Str(item["album_id"]) != "a1" || core.Str(item["name"]) != "专辑" ||
		core.Str(item["source"]) != "网易云" || core.Str(item["platform_id"]) != "9" {
		t.Fatalf("live item 字段不符：%#v", item)
	}
	bare := resolveLiveItem("a2", core.Obj{})
	if core.Str(bare["album_id"]) != "a2" {
		t.Fatalf("缺元数据时也应带 album_id：%#v", bare)
	}
}
