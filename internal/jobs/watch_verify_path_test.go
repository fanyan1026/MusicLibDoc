package jobs

// 实时监听、歌词核对、自动刮削选曲的路径测试。
//
// 这三块都在「决定哪些文件要重新入库/要联网」的关口上：监听路径判错会漏扫或
// 空扫，核对判错会把好歌词标成错误，选曲判错会让整库被反复重跑。
// 全部用临时目录与内存结构驱动，不联网、不依赖真实音频。

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
	"time"

	"github.com/fsnotify/fsnotify"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/library"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
	"github.com/fanyan1026/MusicLibDoc/internal/model/state"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func initJobsTestData(t *testing.T) {
	t.Helper()
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
}

// 监听失败的目录要能被记录、去重、排序、清空：失败清单是 30 秒重试的输入。
func TestWatchFailedDirTracking(t *testing.T) {
	t.Cleanup(func() {
		watchFailMu.Lock()
		watchFailed = map[string]bool{}
		watchFailMu.Unlock()
	})

	markWatchFailed("/vol/b", os.ErrPermission)
	markWatchFailed("/vol/b", os.ErrPermission) // 重复失败不应产生第二条
	markWatchFailed("/vol/a", os.ErrNotExist)
	got := failedWatchDirs()
	if !reflect.DeepEqual(got, []string{"/vol/a", "/vol/b"}) {
		t.Fatalf("失败清单应去重并按路径排序，实际 %v", got)
	}
	clearWatchFailed("/vol/a")
	if got := failedWatchDirs(); !reflect.DeepEqual(got, []string{"/vol/b"}) {
		t.Fatalf("清空后只剩 /vol/b，实际 %v", got)
	}
	clearWatchFailed("/vol/b")
	if got := failedWatchDirs(); len(got) != 0 {
		t.Fatalf("全部清空后应为空，实际 %v", got)
	}
}

// isWatchablePath 是「事件要不要触发扫描」的闸门：临时文件/隐藏文件/非音频
// 必须过滤掉，库内音频要返回它所在目录。
func TestIsWatchablePath(t *testing.T) {
	initJobsTestData(t)
	lib := t.TempDir()
	sub := filepath.Join(lib, "专辑")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	cfg := map[string]any{"music_dirs": []interface{}{lib}}

	cases := []struct {
		name string
		path string
		want string
		ok   bool
	}{
		{"空路径", "", "", false},
		{"隐藏文件", filepath.Join(lib, ".DS_Store"), "", false},
		{"下载中间文件", filepath.Join(lib, "a.flac.part"), "", false},
		{"非音频", filepath.Join(lib, "cover.jpg"), "", false},
		{"目录本身", sub, sub, true},
		{"库内音频", filepath.Join(sub, "a.flac"), sub, true},
		{"库内歌词", filepath.Join(sub, "a.lrc"), sub, true},
		{"库外音频", filepath.Join(outside, "a.flac"), "", false},
	}
	for _, c := range cases {
		dir, ok := isWatchablePath(c.path, cfg)
		if ok != c.ok || dir != c.want {
			t.Errorf("%s: isWatchablePath(%q)=(%q,%v)，应为 (%q,%v)", c.name, c.path, dir, ok, c.want, c.ok)
		}
	}
}

// 实时监听需要跟扫描层保持一致：库内软链专辑目录指向其它卷时，
// 目录内文件事件也必须能通过 isWatchablePath 并订阅到该目录。
func TestWatchFollowsLibrarySymlinkDir(t *testing.T) {
	initJobsTestData(t)
	lib := t.TempDir()
	outside := t.TempDir()
	sub := filepath.Join(outside, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(lib, "album-link")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("当前环境无法创建软链：%v", err)
	}
	// 库内软链指向库外：管理员显式授权目标目录后，监听必须放行并返回逻辑路径所在目录。
	store.SetAllowedSymlinkTargetsForTest([]string{outside})
	t.Cleanup(func() { store.SetAllowedSymlinkTargetsForTest(nil) })
	cfg := map[string]any{"music_dirs": []interface{}{lib}, "allowed_symlink_dirs": []interface{}{outside}}
	gotDir, ok := isWatchablePath(filepath.Join(link, "a.flac"), cfg)
	if !ok || gotDir != filepath.Clean(link) {
		t.Fatalf("软链专辑目录内音频应可监听：dir=%q ok=%v", gotDir, ok)
	}

	w, err := fsnotify.NewWatcher()
	if err != nil {
		t.Fatalf("创建 watcher 失败：%v", err)
	}
	defer w.Close()
	watched := map[string]bool{}
	addWatchTree(w, lib, watched, map[string]bool{})
	for _, want := range []string{lib, link, filepath.Join(link, "sub")} {
		if !watched[want] {
			t.Fatalf("应订阅软链目录 %s，实际 %v", want, watched)
		}
	}
	// 软链成环不能无限递归。
	loop := filepath.Join(lib, "loop")
	if err := os.Symlink(lib, loop); err == nil {
		addWatchTree(w, lib, watched, map[string]bool{})
		if watched[loop] {
			t.Fatalf("指向已遍历目录的软链环路不应重复订阅：%v", watched)
		}
	}
}

// 未在 allowed_symlink_dirs 中的库外目录软链不得订阅、不得递归进入。
func TestWatchSkipsUnauthorizedSymlinkDir(t *testing.T) {
	initJobsTestData(t)
	store.SetAllowedSymlinkTargetsForTest(nil)
	t.Cleanup(func() { store.SetAllowedSymlinkTargetsForTest(nil) })
	lib := t.TempDir()
	outside := t.TempDir()
	sub := filepath.Join(outside, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(lib, "evil-link")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("当前环境无法创建软链：%v", err)
	}
	w, err := fsnotify.NewWatcher()
	if err != nil {
		t.Fatalf("创建 watcher 失败：%v", err)
	}
	defer w.Close()
	watched := map[string]bool{}
	addWatchTree(w, lib, watched, map[string]bool{})
	if watched[link] || watched[sub] {
		t.Fatalf("未授权库外软链目录不应被订阅：%v", watched)
	}
	if !watched[lib] {
		t.Fatalf("音乐根自身应照常订阅：%v", watched)
	}
}

// 旧配置/手改配置里指向文件系统根的软链音乐根：扫描会拒绝，监听也必须
// 使用同一根校验，否则仍会递归订阅整盘；暂不存在的根则保持等待挂载。
func TestWatchSkipsFilesystemRootMusicDir(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("不在 Windows 临时目录创建指向盘根的链接，避免清理阶段沿链接遍历整盘")
	}
	initJobsTestData(t)
	root := t.TempDir()
	link := filepath.Join(root, "root-link")
	if err := os.Symlink(string(os.PathSeparator), link); err != nil {
		t.Skipf("当前环境无法创建软链：%v", err)
	}
	t.Cleanup(func() { _ = os.Remove(link) })
	if store.ValidMusicDir(link) {
		t.Fatal("指向文件系统根的音乐根不得进入监听")
	}
	if !store.ValidMusicDir(t.TempDir()) {
		t.Fatal("普通音乐目录应允许监听")
	}
	if store.ValidMusicDir(filepath.Join(root, "missing")) {
		t.Fatal("暂不存在的音乐根应等待挂载，不应视为已就绪")
	}
}

// 音乐根本身是软链时，失败记录里的真实路径不在逻辑根 s.dirs 下；重试边界
// 必须同时认可真实音乐根与白名单目标，否则白名单内软链目录永远无法补订阅。
func TestRetryFailedWatchesWithSymlinkedMusicRoot(t *testing.T) {
	initJobsTestData(t)
	store.SetAllowedSymlinkTargetsForTest(nil)
	t.Cleanup(func() {
		store.SetAllowedSymlinkTargetsForTest(nil)
		watchFailMu.Lock()
		watchFailed = map[string]bool{}
		watchFailMu.Unlock()
	})
	realRoot := t.TempDir()
	outside := t.TempDir()
	album := filepath.Join(outside, "album")
	if err := os.MkdirAll(album, 0o755); err != nil {
		t.Fatal(err)
	}
	rootLink := filepath.Join(t.TempDir(), "music-root")
	if err := os.Symlink(realRoot, rootLink); err != nil {
		t.Skipf("当前环境无法创建软链：%v", err)
	}
	link := filepath.Join(realRoot, "album-link")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("当前环境无法创建软链：%v", err)
	}
	store.SetAllowedSymlinkTargetsForTest([]string{outside})
	markWatchFailed(link, os.ErrPermission)

	w, err := fsnotify.NewWatcher()
	if err != nil {
		t.Fatalf("创建 watcher 失败：%v", err)
	}
	defer w.Close()
	watched := map[string]bool{}
	retryFailedWatches(w, watched, map[string]bool{}, []string{rootLink})
	if !watched[link] {
		t.Fatalf("软链音乐根下白名单内的软链目录应重试订阅成功，实际 %v", watched)
	}

	// 撤销白名单后，新失败的库外软链不能在重试时绕过真实根边界。
	store.SetAllowedSymlinkTargetsForTest(nil)
	second := filepath.Join(realRoot, "album-link-2")
	if err := os.Symlink(outside, second); err != nil {
		t.Skipf("当前环境无法创建软链：%v", err)
	}
	markWatchFailed(second, os.ErrPermission)
	retryFailedWatches(w, watched, map[string]bool{}, []string{rootLink})
	if watched[second] {
		t.Fatalf("撤销白名单后未授权软链不得补订阅：%v", watched)
	}
}

// 订阅整棵树：隐藏目录与排除目录要整支跳过，重复订阅不能重复 Add。
func TestAddAndRemoveWatchTree(t *testing.T) {
	initJobsTestData(t)
	lib := t.TempDir()
	for _, d := range []string{"album-a", "album-b", ".hidden", "skip-me"} {
		if err := os.MkdirAll(filepath.Join(lib, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	w, err := fsnotify.NewWatcher()
	if err != nil {
		t.Fatalf("创建 watcher 失败：%v", err)
	}
	defer w.Close()

	watched := map[string]bool{}
	excludes := map[string]bool{"skip-me": true}
	addWatchTree(w, lib, watched, excludes)
	for _, want := range []string{lib, filepath.Join(lib, "album-a"), filepath.Join(lib, "album-b")} {
		if !watched[want] {
			t.Fatalf("应订阅 %s，实际 %v", want, watched)
		}
	}
	for _, noWant := range []string{filepath.Join(lib, ".hidden"), filepath.Join(lib, "skip-me")} {
		if watched[noWant] {
			t.Fatalf("不应订阅 %s：%v", noWant, watched)
		}
	}
	before := len(watched)
	addWatchTree(w, lib, watched, excludes) // 幂等
	if len(watched) != before {
		t.Fatalf("重复订阅不应新增条目：%d -> %d", before, len(watched))
	}

	removeWatchTree(w, filepath.Join(lib, "album-a"), watched)
	if watched[filepath.Join(lib, "album-a")] {
		t.Fatal("removeWatchTree 应摘掉该子树")
	}
	if !watched[lib] {
		t.Fatal("removeWatchTree 不能误删父目录订阅")
	}
}

// 失败目录 30 秒重试：已订阅/目录消失/隐藏/排除的条目要清掉，
// 只有仍存在且可订阅的目录才会成功补订阅。
func TestRetryFailedWatches(t *testing.T) {
	initJobsTestData(t)
	t.Cleanup(func() {
		watchFailMu.Lock()
		watchFailed = map[string]bool{}
		watchFailMu.Unlock()
	})
	lib := t.TempDir()
	live := filepath.Join(lib, "live")
	hidden := filepath.Join(lib, ".hidden")
	excluded := filepath.Join(lib, "skip")
	for _, d := range []string{live, hidden, excluded} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	missing := filepath.Join(lib, "gone")

	for _, d := range []string{live, hidden, excluded, missing} {
		markWatchFailed(d, os.ErrPermission)
	}
	w, err := fsnotify.NewWatcher()
	if err != nil {
		t.Fatalf("创建 watcher 失败：%v", err)
	}
	defer w.Close()

	watched := map[string]bool{}
	retryFailedWatches(w, watched, map[string]bool{"skip": true}, nil)

	if !watched[live] {
		t.Fatalf("仍存在的目录应补订阅成功，实际 %v", watched)
	}
	if watched[hidden] || watched[excluded] {
		t.Fatalf("隐藏/排除目录不应补订阅：%v", watched)
	}
	if got := failedWatchDirs(); len(got) != 0 {
		t.Fatalf("目录消失或不可订阅的条目应清掉失败记录，实际 %v", got)
	}

	// 已订阅的条目直接清失败记录，不重复 Add。
	markWatchFailed(live, os.ErrPermission)
	retryFailedWatches(w, watched, map[string]bool{}, nil)
	if got := failedWatchDirs(); len(got) != 0 {
		t.Fatalf("已订阅目录的失败记录应被清掉，实际 %v", got)
	}
}

// exclude_dirs 归一签名用于判断配置变化后是否重建会话。
func TestExcludeSig(t *testing.T) {
	if got := excludeSig(map[string]any{}); got != "" {
		t.Fatalf("没有排除目录时签名应为空，实际 %q", got)
	}
	sig := excludeSig(map[string]any{"exclude_dirs": []interface{}{"b", "a"}})
	if sig != "a\x00b" {
		t.Fatalf("签名应排序后拼接，实际 %q", sig)
	}
}

// 软链根的「真实路径 → 逻辑路径」映射：事件用真实路径上报，
// SafeInside/日志必须用配置里的逻辑路径，映射错会让增量扫描全部落到库外。
func TestWatchRootMapMapping(t *testing.T) {
	initJobsTestData(t)
	// 先规范化：Windows TEMP 常是 8.3 短路径（RUNNER~1），
	// ResolveWalkRoot 会解析成长路径，拿原值比较必然不等。
	lib, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("规范化临时目录失败：%v", err)
	}
	lib = filepath.Clean(lib)
	if got := watchRealRoot(lib); got != lib {
		t.Fatalf("普通目录的真实路径应等于自身，实际 %q", got)
	}
	// 不存在的目录：解析失败时退回 Clean 后的原路径，让订阅失败进入重试流程。
	ghost := filepath.Join(lib, "not-mounted")
	if got := watchRealRoot(ghost); got != filepath.Clean(ghost) {
		t.Fatalf("解析失败应退回原路径，实际 %q", got)
	}

	m := &watchRootMap{}
	// 非软链：不进映射表，toLogical 原样返回。
	if real := m.add(lib); real != lib || len(m.pairs) != 0 {
		t.Fatalf("普通目录不应登记映射：%q %v", real, m.pairs)
	}

	realRoot := filepath.Join("vol", "real", "lib")
	m.pairs = []watchRootPair{
		{real: realRoot, logical: filepath.Join("vol", "logic-b")},
		{real: realRoot, logical: filepath.Join("vol", "logic-a")},
	}
	gotAll := m.toLogicalAll(filepath.Join(realRoot, "album", "a.flac"))
	wantAll := []string{
		filepath.Join("vol", "logic-b", "album", "a.flac"),
		filepath.Join("vol", "logic-a", "album", "a.flac"),
	}
	if !reflect.DeepEqual(gotAll, wantAll) {
		t.Fatalf("同一真实目录的两个逻辑根都要映射：%v，应为 %v", gotAll, wantAll)
	}
	if got := m.toLogicalAll(realRoot)[0]; got != filepath.Join("vol", "logic-b") {
		t.Fatalf("根目录本身应映射为逻辑根，实际 %q", got)
	}
	outside := filepath.Join("vol", "other", "a.flac")
	if got := m.toLogicalAll(outside); !reflect.DeepEqual(got, []string{outside}) {
		t.Fatalf("库外路径应原样返回：%v", got)
	}
	// 嵌套根：add() 会按真实路径长度降序排列，最长前缀（/lib/sub）先命中。
	nested := &watchRootMap{pairs: []watchRootPair{
		{real: filepath.Join("vol", "lib", "sub"), logical: filepath.Join("vol", "L2")},
		{real: filepath.Join("vol", "lib"), logical: filepath.Join("vol", "L1")},
	}}
	if got := nested.toLogicalAll(filepath.Join("vol", "lib", "sub", "x.flac"))[0]; got != filepath.Join("vol", "L2", "x.flac") {
		t.Fatalf("嵌套根应取最具体的映射，实际 %q", got)
	}
	// 嵌套根也可能同时命中（/lib 与 /lib/sub 都覆盖该路径），
	// 此时按 pairs 顺序全量返回，取第一条即最具体的那个。
	if all := nested.toLogicalAll(filepath.Join("vol", "lib", "sub", "x.flac")); len(all) != 2 {
		t.Fatalf("嵌套根应两个都返回：%v", all)
	}
	// 路径比较的大小写语义跟随平台：Windows 不区分大小写，其它平台区分。
	caseInsensitive := runtime.GOOS == "windows"
	if got := watchPathEqual("/vol/Lib", "/vol/lib"); got != caseInsensitive {
		t.Fatalf("watchPathEqual 大小写语义=%v，本平台应为 %v", got, caseInsensitive)
	}
	if got := watchPathHasPrefix("/vol/LIB/sub", "/vol/lib"); got != caseInsensitive {
		t.Fatalf("watchPathHasPrefix 大小写语义=%v，本平台应为 %v", got, caseInsensitive)
	}
	if !watchPathHasPrefix("/vol/lib/sub", "/vol/lib") {
		t.Fatal("同大小写的子路径必须命中前缀")
	}
}

func TestWatchPathSuffixHandlesUnicodeCaseFold(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "K")
	path := filepath.Join(root, "k", "sub", "x.flac")
	if runtime.GOOS != "windows" {
		if err := os.MkdirAll(filepath.Join(dir, "sub"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "sub", "x.flac"), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(dir, filepath.Join(root, "k")); err != nil {
			t.Skipf("创建大小写变体别名失败: %v", err)
		}
	}
	suffix, ok := watchPathSuffix(path, dir)
	if !ok || suffix != filepath.Join("sub", "x.flac") {
		t.Fatalf("大小写折叠后字节长度不同的路径后缀应正确，得到 %q ok=%v", suffix, ok)
	}
	m := &watchRootMap{pairs: []watchRootPair{{real: dir, logical: filepath.Join(root, "logical")}}}
	got := m.toLogicalAll(path)
	want := filepath.Join(root, "logical", "sub", "x.flac")
	if len(got) != 1 || got[0] != want {
		t.Fatalf("事件路径应映射回正确逻辑路径，得到 %v，应为 %q", got, want)
	}
}

// 歌词正文归一：LRC 与纯正文走同一套清洗，制作名单与纯音乐占位不算歌词行。
func TestVerifyBodyHelpers(t *testing.T) {
	if got := core.VerifySongKey("晴天 (Live)"); got == "" || got == "晴天 (Live)" {
		t.Fatalf("歌名归一应去掉括注，实际 %q", got)
	}
	lrc := "[00:01.00]第一句\n[ar:某人]\n[00:03.00]第二句"
	if got := verifyBodyText(lrc); got != "第一句\n第二句" {
		t.Fatalf("LRC 应只保留正文行，实际 %q", got)
	}
	if got := verifyBodyText("  \n纯正文  "); got != "纯正文" {
		t.Fatalf("纯正文应去空白，实际 %q", got)
	}
	if got := verifyNormBody("Hello，世界！"); got != "hello世界" {
		t.Fatalf("归一化只留汉字/字母/数字，实际 %q", got)
	}
	lines := VerifyLyricLines("作词 : 某人\n第一句\n纯音乐\n第二句")
	if !reflect.DeepEqual(lines, []string{"第一句", "第二句"}) {
		t.Fatalf("应过滤制作名单与纯音乐占位，实际 %v", lines)
	}

	if got := bigrams(""); len(got) != 0 {
		t.Fatalf("空串二元组应为空，实际 %v", got)
	}
	if got := bigrams("a"); !got["a"] {
		t.Fatalf("单字符应保留自身，实际 %v", got)
	}
	if got := bigrams("ab"); !got["ab"] || len(got) != 1 {
		t.Fatalf("两字符只有一个二元组，实际 %v", got)
	}

	if got := LyricSimilarityPy("", "x"); got != 0 {
		t.Fatalf("空正文相似度应为 0，实际 %v", got)
	}
	a := "[00:01.00]第一句歌词\n[00:03.00]第二句歌词"
	if got := LyricSimilarityPy(a, a); got != 1 {
		t.Fatalf("完全相同的正文相似度应为 1，实际 %v", got)
	}
	b := "[00:01.00]完全不同\n[00:03.00]毫不相干"
	if got := LyricSimilarityPy(a, b); got != 0 {
		t.Fatalf("无交集应为 0，实际 %v", got)
	}
	c := "[00:01.00]第一句歌词\n[00:03.00]另一句"
	if got := LyricSimilarityPy(a, c); got <= 0 || got >= 1 {
		t.Fatalf("部分命中应在 (0,1) 之间，实际 %v", got)
	}

	if BodyMentionsPy("[00:01.00]晴天 故事", "晴天") != true {
		t.Fatal("正文出现歌名应判为 true")
	}
	if BodyMentionsPy("[00:01.00]晴天 故事", "晴") != false {
		t.Fatal("少于 2 个字的词不参与加分")
	}
	if BodyMentionsPy("[00:01.00]x", "") != false {
		t.Fatal("空词应返回 false")
	}

	cases := map[float64]int{0.5: 0, 1.5: 2, 2.5: 2, 3.5: 4}
	for in, want := range cases {
		if got := pyRound(in); got != want {
			t.Errorf("pyRound(%v)=%d，应为 %d（银行家舍入）", in, got, want)
		}
	}
}

// ReadVerifyBody / checkTrack：本地正文读不出来、句数不足、纯音乐占位时要给出
// 「无需核对/无法核对」的明确状态，而不是硬猜一个 ok。
func TestCheckTrackWithoutPlatformCandidates(t *testing.T) {
	initJobsTestData(t)
	lib := t.TempDir()
	lrc := filepath.Join(lib, "a.lrc")
	body := "[00:01.00]第一句\n[00:03.00]第二句\n[00:05.00]第三句"
	if err := os.WriteFile(lrc, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateConfig(func(cfg map[string]any) error {
		cfg["music_dirs"] = []interface{}{lib}
		return nil
	}); err != nil {
		t.Fatalf("写配置失败：%v", err)
	}

	recTrack := codec.TrackFromObj(map[string]any{"id": "t1", "name": "歌", "title": "歌", "path": filepath.Join(lib, "a.flac"), "lrc_path": lrc})
	if got := ReadVerifyBody(recTrack, library.Tracks); got != "第一句\n第二句\n第三句" {
		t.Fatalf("应读出正文，实际 %q", got)
	}
	if got := ReadVerifyBody(codec.TrackFromObj(map[string]any{"id": "t1", "path": filepath.Join(lib, "a.flac")}), library.Tracks); got != "" {
		t.Fatalf("没有 lrc_path 应返回空，实际 %q", got)
	}
	// 歌词在库外：不允许读（防止被 path 字段带出任意文件）。
	outsideLrc := filepath.Join(t.TempDir(), "x.lrc")
	if err := os.WriteFile(outsideLrc, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := ReadVerifyBody(codec.TrackFromObj(map[string]any{"path": filepath.Join(lib, "a.flac"), "lrc_path": outsideLrc}), library.Tracks); got != "" {
		t.Fatalf("库外歌词不应读取，实际 %q", got)
	}

	// 纯音乐标记：默认跳过核对并说明原因。
	out := checkTrackWithRepo(model.Track{ID: "i1", Name: "inst", ManualFlags: state.ManualFlags{Instrumental: true}}, true, testRuntime(nil), 5, 2, 0.3, 0.55, library.Tracks)
	if out.Status != "unknown" || !out.Instrumental {
		t.Fatalf("纯音乐应跳过核对：%#v", out)
	}
	// 关掉该开关后要真的去核对（这里本地歌词不足 3 句 → 无法核对）。
	out = checkTrackWithRepo(model.Track{ID: "i1", ManualFlags: state.ManualFlags{Instrumental: true}}, false, testRuntime(map[string]any{"verify_skip_instrumental": false}), 5, 2, 0.3, 0.55, library.Tracks)
	if out.Status != "unknown" || out.Instrumental {
		t.Fatalf("关闭开关后应走正常核对流程：%#v", out)
	}

	// 本地不足 3 句：不再本地拦截，交给联网核对；平台全关时明确报未核对。
	// 片段包含率单独验证，避免测试依赖外网平台。
	short := model.Track{ID: "t2", Name: "短", Path: filepath.Join(lib, "a.flac")}
	shortLrc := filepath.Join(lib, "short.lrc")
	if err := os.WriteFile(shortLrc, []byte("[00:01.00]只有一句"), 0o644); err != nil {
		t.Fatal(err)
	}
	short.LrcPath = shortLrc
	out = checkTrackWithRepo(short, true, testRuntime(map[string]any{"providers": map[string]any{"netease": false, "qq": false}, "lrclib": map[string]any{"enabled": false}}), 5, 2, 0.3, 0.55, library.Tracks)
	if out.Status != "unknown" || !containsStr(out.Detail, "平台没有找到") {
		t.Fatalf("不足 3 句应进入联网核对并明确报平台未找到：%#v", out)
	}
	if sim := LyricContainmentPy("[00:01.00]只有一句", "[00:01.00]只有一句\n[00:03.00]第二句"); sim != 1 {
		t.Fatalf("短样本包含率应命中本地句子：%v", sim)
	}

	// 纯音乐占位歌词。
	placeholder := model.Track{ID: "t3", Name: "占位", Path: filepath.Join(lib, "a.flac")}
	phLrc := filepath.Join(lib, "ph.lrc")
	if err := os.WriteFile(phLrc, []byte("[00:01.00]纯音乐\n[00:02.00]请欣赏\n[00:03.00]谢谢"), 0o644); err != nil {
		t.Fatal(err)
	}
	placeholder.LrcPath = phLrc
	out = checkTrackWithRepo(placeholder, true, testRuntime(nil), 5, 2, 0.3, 0.55, library.Tracks)
	if !out.Instrumental {
		t.Fatalf("占位歌词应判为纯音乐：%#v", out)
	}

	// 有本地歌词但所有平台都关掉：必须明确「平台没找到」，不能给 ok。
	cfg := map[string]any{"providers": map[string]any{"netease": false, "qq": false}, "lrclib": map[string]any{"enabled": false}}
	out = checkTrackWithRepo(recTrack, true, testRuntime(cfg), 0, 0, 0.3, 0.55, library.Tracks)
	if out.Status != "unknown" {
		t.Fatalf("没有平台候选时应 unknown：%#v", out)
	}
	if detail := out.Detail; detail == "" || !containsStr(detail, "平台没有找到") {
		t.Fatalf("应说明平台没找到，实际 %q", detail)
	}
}

// 自动刮削的入队判据：纯音乐/信息级提醒/人工锁定都不能进联网队列。
func TestAutoNeedsAction(t *testing.T) {
	cases := []struct {
		name string
		rec  map[string]any
		want bool
	}{
		{"纯音乐", map[string]any{"instrumental": true, "status": "bad"}, false},
		{"既无 lrc 也无内嵌", map[string]any{"status": "ok"}, true},
		{"只有内嵌歌词", map[string]any{"inline_key": "h1", "status": "ok"}, true},
		{"状态 bad", map[string]any{"lrc_path": "/a.lrc", "status": "bad"}, true},
		{"信息级提醒", map[string]any{"lrc_path": "/a.lrc", "status": "ok",
			"issues": []interface{}{map[string]any{"code": "inline_only", "level": "info", "manual": true}}}, false},
		{"人工锁定", map[string]any{"lrc_path": "/a.lrc", "issues": []interface{}{
			map[string]any{"code": "lyric_missing", "fix": "download_lyric", "manual": true}}}, false},
		{"没有修复动作", map[string]any{"lrc_path": "/a.lrc", "issues": []interface{}{
			map[string]any{"code": "tag_mismatch"}}}, false},
		{"重复歌词不自动处理", map[string]any{"lrc_path": "/a.lrc", "issues": []interface{}{
			map[string]any{"code": "lrc_wrong", "fix": "download_lyric",
				"extra": map[string]any{"reason": "duplicate"}}}}, false},
		{"可自动修复", map[string]any{"lrc_path": "/a.lrc", "issues": []interface{}{
			map[string]any{"code": "lyric_missing", "fix": "download_lyric"}}}, true},
	}
	for _, c := range cases {
		if got := AutoNeedsAction(codec.TrackFromObj(c.rec)); got != c.want {
			t.Errorf("%s: AutoNeedsAction=%v，应为 %v", c.name, got, c.want)
		}
	}
}

// 选曲：签名未变的跳过；变了但不需要处理的只记基线；需要处理的按路径排序后
// 按 batch 截断——顺序固定才不会让积压曲目长期轮不到。
func TestAutoScrapePick(t *testing.T) {
	tracks := map[string]any{
		// a / e：真正缺歌词，需要联网处理；排序后 e（路径更小）应排前。
		"a": map[string]any{"id": "a", "sig": "s-a", "path": "/lib/a.flac", "status": "ok"},
		"e": map[string]any{"id": "e", "sig": "s-e", "path": "/lib/0.flac", "status": "ok"},
		// b / c：签名变了但已有歌词，只需推进基线。
		"b":   map[string]any{"id": "b", "sig": "s-b", "path": "/lib/b.flac", "lrc_path": "/lib/b.lrc", "status": "ok"},
		"c":   map[string]any{"id": "c", "sig": "s-c", "path": "/lib/c.flac", "lrc_path": "/lib/c.lrc", "status": "ok"},
		"d":   map[string]any{"id": "d", "sig": "s-d", "auto_sig": "s-d", "status": "ok"}, // 已处理过
		"bad": "不是记录",
	}
	cands, seen := autoScrapePickModels(testTrackModels(tracks), 1)
	if !reflect.DeepEqual(cands, []string{"e"}) {
		t.Fatalf("应只取路径最靠前的 1 首待处理曲目，实际 %v", cands)
	}
	seenSet := map[string]bool{}
	for _, id := range seen {
		seenSet[id] = true
	}
	for _, id := range []string{"b", "c"} {
		if !seenSet[id] {
			t.Fatalf("%s 签名变了但无需处理，应进 markSeen：%v", id, seen)
		}
	}
	if seenSet["d"] {
		t.Fatalf("签名未变的曲目不该出现在任何列表：%v", seen)
	}

	cands, _ = autoScrapePickModels(testTrackModels(tracks), 0)
	if !reflect.DeepEqual(cands, []string{"e"}) {
		t.Fatalf("batch<1 应按 1 处理，实际 %v", cands)
	}
	cands, _ = autoScrapePickModels(testTrackModels(tracks), 10)
	if !reflect.DeepEqual(cands, []string{"e", "a"}) {
		t.Fatalf("应按路径排序返回全部待处理曲目，实际 %v", cands)
	}
}

// 摘要段与 Throttle：同样的状态在 30 秒窗口内只落盘一次，
// 否则实时监控每几秒一次的短周期会把 config.json 反复 fsync。
func TestAutoStatePartsAndThrottle(t *testing.T) {
	initJobsTestData(t)
	if got := autoStatePart("", "x", nil); got.Code != "" {
		t.Fatalf("空 code 应返回零值，实际 %#v", got)
	}
	part := autoStatePart("auto_done_partial", "完成 1 首", model.NoteParams{"n": 1})
	if part.Code != "auto_done_partial" || part.Message != "完成 1 首" {
		t.Fatalf("摘要段字段不符：%#v", part)
	}
	list := autoStatePartList([]autoscrapePart{part, {}, autoStatePart("x", "y", nil)})
	if len(list) != 2 {
		t.Fatalf("空段应被过滤，实际 %v", list)
	}

	autoStateThrottle.mu.Lock()
	autoStateThrottle.status, autoStateThrottle.summary, autoStateThrottle.at = "", "", time.Time{}
	autoStateThrottle.mu.Unlock()

	setAutoScrapeState("done", "完成", autoStatePart("auto_done", "完成", nil))
	first := store.LoadConfig()["auto_scrape"].(map[string]any)
	if core.Str(first["last_status"]) != "done" || core.Str(first["last_summary"]) != "完成" {
		t.Fatalf("状态未落盘：%#v", first)
	}
	if parts, _ := first["last_summary_parts"].([]interface{}); len(parts) != 1 {
		t.Fatalf("摘要段未落盘：%#v", first["last_summary_parts"])
	}

	// 窗口内重复上报被节流：配置里的 last_run 不变。
	firstRun := core.NumOr(first["last_run"], 0)
	setAutoScrapeState("done", "完成", autoStatePart("auto_done", "完成", nil))
	if got := core.NumOr(store.LoadConfig()["auto_scrape"].(map[string]any)["last_run"], 0); got != firstRun {
		t.Fatalf("窗口内重复上报不应改写配置：%v -> %v", firstRun, got)
	}

	// 状态变化必须落盘，并清掉上一轮的段（本次不带 parts）。
	setAutoScrapeState("error", "失败")
	second := store.LoadConfig()["auto_scrape"].(map[string]any)
	if core.Str(second["last_status"]) != "error" {
		t.Fatalf("状态变化应落盘，实际 %#v", second)
	}
	if _, has := second["last_summary_parts"]; has {
		t.Fatalf("本轮没有段时应清掉上一轮的段：%#v", second)
	}
	if snap := Default.AutoScrapeSnapshot(); snap.LastStatus != "error" {
		t.Fatalf("AutoScrapeSnapshot 应反映最新状态：%#v", snap)
	}
}

// 完成集合的两种来源：任务 summary 优先，没有时退回本轮候选；
// 任务已结束时 done_ids 也要能解析出来。
func TestCompletedAndDoneIDs(t *testing.T) {
	if got := completedAutoIDs(nil, []string{"x"}); !reflect.DeepEqual(got, []string{"x"}) {
		t.Fatalf("没有任务时应退回 fallback，实际 %v", got)
	}
	j := &Job{Logs: []model.JobLog{}, Summary: map[string]any{"scope_ids": []interface{}{"a", "b"}, "done_ids": []interface{}{"a"}}, ID: "j1"}
	if got := completedAutoIDs(j, []string{"x"}); !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Fatalf("应优先用任务 summary 的 scope_ids，实际 %v", got)
	}
	if got := autoDoneIDs(j); !reflect.DeepEqual(got, []string{"a"}) {
		t.Fatalf("done_ids 解析失败，实际 %v", got)
	}
	if got := autoDoneIDs(nil); got != nil {
		t.Fatalf("没有任务时应返回 nil，实际 %v", got)
	}
	if got := autoDoneIDs(&Job{Logs: []model.JobLog{}, Summary: map[string]any{}, ID: "j2"}); len(got) != 0 {
		t.Fatalf("没有 done_ids 时应返回空，实际 %v", got)
	}

	// 已结束的任务立即返回，不需要等超时（这条不许 sleep）。
	if !waitJob(nil, time.Hour) {
		t.Fatal("nil 任务应视为已完成")
	}
	done := &Job{Status: "done", Logs: []model.JobLog{}, Summary: map[string]any{}, ID: "d"}
	if !waitJob(done, time.Hour) {
		t.Fatal("done 任务应返回 true")
	}
	failed := &Job{Status: "error", Logs: []model.JobLog{}, Summary: map[string]any{}, ID: "e"}
	if waitJob(failed, time.Hour) {
		t.Fatal("error 任务应返回 false")
	}

	// 任务消息段：没有码时返回零值，有码时把参数复制出来（不能共享同一份 map）。
	if got := jobMessagePart(model.JobSnapshot{}); got.Code != "" {
		t.Fatalf("没有 message_code 时应返回零值，实际 %#v", got)
	}
	params := map[string]any{"n": 1}
	got := jobMessagePart(model.JobSnapshot{MessageCode: "scan_done", MessageParams: params, Message: "扫描完成"})
	if got.Code != "scan_done" || got.Message != "扫描完成" {
		t.Fatalf("任务消息段字段不符：%#v", got)
	}
	cloneOf(t, map[string]any(got.Params)).(map[string]any)["n"] = 2
	if core.NumOr(params["n"], 0) != 1 {
		t.Fatal("任务消息段的参数必须深拷贝")
	}
}

// readDbForTest 同步读一次曲库快照（DbRead 是回调式 API）。
func readDbForTest() map[string]any {
	var out map[string]any
	store.DbRead(func(lib *model.Library) { out = codec.Obj(lib) })
	return out
}

func cloneOf(t *testing.T, v interface{}) interface{} {
	t.Helper()
	m, ok := v.(map[string]any)
	if !ok {
		t.Fatalf("期望 map[string]any，实际 %T", v)
	}
	return m
}

// markAutoResult / markAutoSeen 的重试计数推进：文件签名换了要重置，
// 同一版本连续失败 3 次后放弃，否则每小时都会重跑同一批曲目。
func TestMarkAutoResultRetryBookkeeping(t *testing.T) {
	initJobsTestData(t)
	if err := store.DbChange(func(_ *model.Library, ch *store.Change) {
		ch.DropTable("tracks")
		// 已修好：应清零重试计数并写基线签名。
		ch.SetTrack("ok", codec.TrackFromObj(map[string]any{"id": "ok", "sig": "s1", "lrc_path": "/a.lrc", "auto_try": 2, "auto_try_sig": "s1"}))
		// 仍有问题且上一轮已试 2 次：本轮应推进到 3 并放弃（写 auto_sig）。
		ch.SetTrack("bad", codec.TrackFromObj(map[string]any{"id": "bad", "sig": "s2", "status": "bad", "auto_try": 2, "auto_try_sig": "s2"}))
		// 签名变了：重试计数重置为 1。
		ch.SetTrack("new", codec.TrackFromObj(map[string]any{"id": "new", "sig": "s3", "status": "bad", "auto_try": 5, "auto_try_sig": "old", "auto_sig": "x"}))
	}); err != nil {
		t.Fatalf("写测试曲库失败：%v", err)
	}
	if err := markAutoResult(nil); err != nil {
		t.Fatalf("空 ids 不应报错：%v", err)
	}
	if err := markAutoResult([]string{"ok", "bad", "new", "missing"}); err != nil {
		t.Fatalf("记账失败：%v", err)
	}

	db := readDbForTest()
	tracks := db["tracks"].(map[string]any)
	okRec := tracks["ok"].(map[string]any)
	if core.NumOr(okRec["auto_try"], -1) != 0 || core.Str(okRec["auto_try_sig"]) != "" || core.Str(okRec["auto_sig"]) != "s1" {
		t.Fatalf("已修好的曲目应清零重试并记基线：%#v", okRec)
	}
	badRec := tracks["bad"].(map[string]any)
	if core.NumOr(badRec["auto_try"], 0) != 3 || core.Str(badRec["auto_sig"]) != "s2" {
		t.Fatalf("同一版本第 3 次失败应放弃并写基线：%#v", badRec)
	}
	newRec := tracks["new"].(map[string]any)
	if core.NumOr(newRec["auto_try"], 0) != 1 || core.Str(newRec["auto_sig"]) != "" {
		t.Fatalf("签名变化应重置重试计数并清掉旧基线：%#v", newRec)
	}

	// markAutoSeen 只推进基线签名，不动重试计数。
	if err := markAutoSeen([]string{"bad"}); err != nil {
		t.Fatalf("markAutoSeen 失败：%v", err)
	}
	if err := markAutoSeen(nil); err != nil {
		t.Fatalf("空 ids 不应报错：%v", err)
	}
	seen := readDbForTest()["tracks"].(map[string]any)["bad"].(map[string]any)
	if core.Str(seen["auto_sig"]) != "s2" || core.NumOr(seen["auto_try"], 0) != 3 {
		t.Fatalf("markAutoSeen 只该写基线签名：%#v", seen)
	}
}
