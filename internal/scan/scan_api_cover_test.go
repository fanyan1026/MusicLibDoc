package scan

// scan 包里还有一批「对外包装 + 纯工具」函数长期 0%：它们被 httpapi / jobs 调用，
// 但扫描包自己的用例只测了内部实现（scanLibraryIn / titleFromStem），于是导出层
// 的参数顺序写错、封面 GC 的容量闸门写错，都测不出来。
// 这里把导出层逐个跑一遍，并把「内部与导出必须等价」的关系直接断言掉。

import (
	"github.com/fanyan1026/MusicLibDoc/internal/naming"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/coverlib"
	"github.com/fanyan1026/MusicLibDoc/internal/media"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func scanEnv(t *testing.T) {
	t.Helper()
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	store.ResetDBForTest()
	t.Cleanup(func() {
		store.ResetDBForTest()
		store.InitPathsForTest()
	})
}

// 导出包装必须与内部实现完全一致：参数顺序接反是这里最容易犯的错，
// 而它只会在「标题变成艺人名」这种无报错的形式上表现出来。
func TestTitleFromStemMatchesInternal(t *testing.T) {
	cases := [][2]string{
		{"01 - 晴天", "周杰伦"},
		{"周杰伦 - 晴天", "周杰伦"},
		{"晴天", ""},
		{"", ""},
		{"03 - a - b", "a"},
	}
	for _, c := range cases {
		want := titleFromStem(c[0], c[1], c[1])
		if got := naming.TitleFromStem(c[0], c[1], c[1]); got != want {
			t.Fatalf("naming.TitleFromStem(%q,%q) = %q，内部实现 %q", c[0], c[1], got, want)
		}
	}
}

func TestArtistMainAndFeat(t *testing.T) {
	raw := "周杰伦 feat. 费玉清"
	if got := ArtistMainOf(raw); got != "周杰伦" {
		t.Fatalf("主艺人 = %q", got)
	}
	feat := ArtistFeatOf(raw)
	if len(feat) != 1 || feat[0] != "费玉清" {
		t.Fatalf("合作艺人 = %v", feat)
	}
	// 没有 feat 标记时不能把整个名字当合作艺人。
	if got := ArtistFeatOf("周杰伦"); len(got) != 0 {
		t.Fatalf("无 feat 时应为空，实际 %v", got)
	}
	// 常见写法都要剪干净：featCutRe 因为 \b 只能吃到 "feat"，"feat." 会留下前导点。
	for _, raw := range []string{"A feat.B", "A ft. B", "A，合唱B"} {
		if f := ArtistFeatOf(raw); len(f) != 1 || strings.HasPrefix(f[0], ".") {
			t.Fatalf("%q 的合作艺人没剪干净：%v", raw, f)
		}
	}
}

func TestAddIssueDropIssueRoundTrip(t *testing.T) {
	scanEnv(t)
	rec := codec.TrackFromObj(map[string]any{"id": "t1", "title": "歌", "artist": "歌手", "album": "专辑"})

	AddIssue(&rec, "tag_missing_title", "warn", "标题为空", "补标题", nil)
	if len(IssueList(rec)) != 1 {
		t.Fatalf("应有一条 issue：%v", IssueList(rec))
	}
	// 同一 code 再加一次是替换而不是堆积：前端按 code 去重渲染。
	AddIssue(&rec, "tag_missing_title", "warn", "标题为空", "补标题", model.NoteParams{"x": 1})
	if n := len(IssueList(rec)); n != 1 {
		t.Fatalf("同 code 应替换，实际 %d 条", n)
	}
	if extra := GetExtra(IssueList(rec)[0]); core.Str(extra["x"]) != "1" {
		t.Fatalf("extra 未保留：%v", extra)
	}

	DropIssue(&rec, "tag_missing_title")
	// 清空后必须是空切片而不是 nil：nil 会被序列化成 null，前端 length 直接崩。
	if rec.Issues == nil || len(rec.Issues) != 0 {
		t.Fatalf("清空后应是空切片，实际 %#v", rec.Issues)
	}
	objIssues, ok := codec.Obj(rec)["issues"].([]interface{})
	if !ok {
		t.Fatalf("落库 issues 类型应为数组，实际 %#v", codec.Obj(rec)["issues"])
	}
	if len(objIssues) != 0 {
		t.Fatalf("清空后 issues 应为空数组，实际 %#v", objIssues)
	}
}

func TestLyricSigAndDiff(t *testing.T) {
	entries := []Entry{
		{Start: 1.04, Text: "第一句"},
		{Start: 2.06, Text: "第二句"},
	}
	sig := lyricSig(entries)
	if len(sig) != 2 || sig[0] != "1.0|第一句" {
		t.Fatalf("签名格式不对：%v", sig)
	}
	// 时间戳按十分之一秒取整后再比较：1.04 与 1.0 必须视为同一行。
	// 第四个返回值是「差异超限、需要覆盖」，不是 ok——搞反会让覆盖判断整段反过来。
	bLen, aLen, diff, overwrite := lyricDiff(entries, "[00:01.00]第一句\n[00:02.10]第二句")
	if bLen != 2 || aLen != 2 || diff != 0 || overwrite {
		t.Fatalf("相同歌词判读不对：b=%d a=%d diff=%d overwrite=%v", bLen, aLen, diff, overwrite)
	}
	// 完全不同的歌词必须判「需要覆盖」。
	if _, _, diff, overwrite := lyricDiff(entries, "[00:01.00]别的\n[00:02.00]句子"); diff == 0 || !overwrite {
		t.Fatalf("全不同应 diff>0 且 overwrite=true：diff=%d overwrite=%v", diff, overwrite)
	}
	// 内联文本解析不出任何行时不应误判为「全部不同」。
	if _, _, _, overwrite := lyricDiff(entries, "不是歌词"); overwrite {
		t.Fatal("空解析结果应返回 overwrite=false，调用方据此跳过覆盖")
	}
}

func TestNormalizeFallbackAlbumNames(t *testing.T) {
	tracks := codec.TracksFromObj([]map[string]any{
		{"id": "1", "album_dir": `C:\Music\周杰伦\七里香`, "album_name": "", "album_display": "", "title": "晴天"},
		{"id": "2", "album_dir": "/music/x/y", "album_name": "已有专辑", "album_display": "已有专辑", "title": "x"},
		{"id": "3", "album_dir": "/music/x/y", "album_name": "", "album_display": "", "title": "y"},
	})
	NormalizeFallbackAlbumNames(tracks)
	if got := tracks[0].AlbumName; got != "" {
		t.Fatalf("同目录只有兜底名时不应改写，得到 %q", got)
	}
	if got := tracks[2].AlbumName; got != "已有专辑" {
		t.Fatalf("同目录兜底名应归并到真实名，得到 %q", got)
	}
	if got := tracks[2].AlbumDisplay; got != "已有专辑" {
		t.Fatalf("同目录兜底显示名应归并到真实名，得到 %q", got)
	}
	if got := tracks[1].AlbumName; got != "已有专辑" {
		t.Fatalf("真实专辑名不应被改写，得到 %q", got)
	}
}

func TestCoverCacheLimitAndGC(t *testing.T) {
	scanEnv(t)

	// 默认值来自 media 常量；配置写 0/负数时仍回落默认，不能变成 0 容量把缓存全清。
	if got := coverlib.CacheLimitBytes(); got <= 0 {
		t.Fatalf("默认容量应大于 0，实际 %d", got)
	}
	if err := store.UpdateConfig(func(cfg map[string]any) error {
		cfg["cover_cache_max_mb"] = 100
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if got, want := coverlib.CacheLimitBytes(), int64(100)<<20; got != want {
		t.Fatalf("配置 100MB 应换算成 %d，实际 %d", want, got)
	}

	// 空曲库：refs/legacyRefs 都是空表，不能返回 nil（调用方直接遍历）。
	refs, legacy := coverlib.CoverStoreRefs()
	if refs == nil || legacy == nil {
		t.Fatal("refs 不能是 nil")
	}
	if len(refs) != 0 || len(legacy) != 0 {
		t.Fatalf("空曲库不应有引用：%v %v", refs, legacy)
	}

	// 空目录上强制 GC：不报错、不删任何东西，四个计数都应为 0。
	if freed, removed, failed, statFailed := coverlib.CoverStoreGC(true); freed != 0 || removed != 0 || failed != 0 || statFailed != 0 {
		t.Fatalf("空缓存 GC 应是全零：freed=%d removed=%d failed=%d stat=%d", freed, removed, failed, statFailed)
	}
	// abort 立刻为真时，MaybeCoverStoreGC 必须连锁都不抢。
	coverlib.MaybeCoverStoreGC(func() bool { return true })
}

func TestCoverStoreGCAbortsOnAbortFunc(t *testing.T) {
	scanEnv(t)
	dir := media.CoverStoreDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	// 一个无引用、且早于「刚写入保护」的缓存文件：force + abort 必须放过它。
	name := filepath.Join(dir, "0123456789abcdef.jpg")
	if err := os.WriteFile(name, []byte("img"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, removed, _, _ := coverlib.CoverStoreGC(true, func() bool { return true })
	if removed != 0 {
		t.Fatalf("abort 为真时不应删除任何文件，实际删了 %d", removed)
	}
	if _, err := os.Stat(name); err != nil {
		t.Fatalf("abort 后文件应仍在：%v", err)
	}
}

func TestScanLibraryWrapperEquivalence(t *testing.T) {
	wireScanHooks(t)
	scanEnv(t)
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "甲", "乙", "01 - 曲.flac"), "")
	writeFile(t, filepath.Join(root, "甲", "乙", "01 - 曲.lrc"), "[00:01.00]一句")

	cfg := testScanConfig(map[string]any{"bi": "zh", "music_dirs": []string{root}})
	plain := ScanLibrary(cfg, nil, true, nil, nil)
	deferred := ScanLibraryDeferred(cfg, nil, true, nil, nil)
	if len(plain.Tracks) != len(deferred.Tracks) {
		t.Fatalf("包装与 Deferred 结果不一致：%d vs %d", len(plain.Tracks), len(deferred.Tracks))
	}
	if len(plain.Tracks) != 1 {
		t.Fatalf("应扫到 1 首，实际 %d；stats=%v", len(plain.Tracks), plain.Stats)
	}

	// 指定根目录的版本：只扫 root，不读 cfg 里的其它目录。
	in := ScanLibraryInDeferred(cfg, nil, true, []string{root}, nil, nil)
	if len(in.Tracks) != 1 {
		t.Fatalf("指定根目录应扫到 1 首，实际 %d", len(in.Tracks))
	}
	// 不可读的根要进 BadRoots，不能静默算成「曲目全被删除」。
	bad := ScanLibraryInDeferred(cfg, nil, true, []string{filepath.Join(t.TempDir(), "不存在")}, nil, nil)
	if len(bad.BadRoots) != 1 {
		t.Fatalf("不可读根应记录到 BadRoots，实际 %v", bad.BadRoots)
	}
}
