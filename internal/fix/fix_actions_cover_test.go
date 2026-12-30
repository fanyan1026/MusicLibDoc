package fix

// 歌词批处理动作（编码转换 / 时间轴清理 / 双语整理 / 简繁转换 / 动作分发）
// 过去一直 0%：只有真正点过这些「修复」按钮并落盘的人才会碰到它们，
// 而它们每一个都会改写用户的歌词文件，出错的代价是歌词被清空或被截断。
// 这里按「预检不写盘、真写必须校验、异常必须拒绝写回」三条契约逐个断言。

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func fixTempDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	// 歌词文本动作现在会校验「歌词落在当前音乐目录内」，测试也必须把临时目录
	// 配成音乐目录，否则这些动作会被权限检查直接拒绝。
	allowMusicDirForTest(t, dir)
	return dir
}

func writeLrcFile(t *testing.T, dir, name string, body []byte) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, body, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestActConvertEncodingRewritesGBK(t *testing.T) {
	dir := fixTempDir(t)
	// 「中文测试歌」的 GBK 字节：检测应认出 gb18030 系编码
	gbk := []byte{0xD6, 0xD0, 0xCE, 0xC4, 0xB2, 0xE2, 0xCA, 0xD4, 0xB8, 0xE8}
	p := writeLrcFile(t, dir, "gbk.lrc", append([]byte("[00:01.00]"), gbk...))
	track := map[string]any{"lrc_path": p}

	msg, err := testActConvertEncoding(track, map[string]any{}, true)
	if err != nil {
		t.Fatalf("预检应成功：%v", err)
	}
	if !strings.Contains(msg, "→ UTF-8") {
		t.Fatalf("预检文案应说明目标编码：%q", msg)
	}
	raw, _ := os.ReadFile(p)
	if string(raw[10:]) != string(gbk) {
		t.Fatal("预检不应改写文件")
	}

	if _, err := testActConvertEncoding(track, map[string]any{}, false); err != nil {
		t.Fatalf("真写应成功：%v", err)
	}
	text, enc, err := ReadLrcText(p)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.EqualFold(enc, "utf-8") || !strings.Contains(text, "中文测试歌") {
		t.Fatalf("转码结果不对：enc=%q text=%q", enc, text)
	}
}

func TestActConvertEncodingUTF16NoBOMAndRefusesBrokenDecode(t *testing.T) {
	dir := fixTempDir(t)
	text := "[ti:标题]\n[00:01.00]你好世界\n"
	rawLE := []byte{}
	for _, u := range utf16.Encode([]rune(text)) {
		rawLE = append(rawLE, byte(u), byte(u>>8))
	}
	p := writeLrcFile(t, dir, "utf16le.lrc", rawLE)
	track := map[string]any{"lrc_path": p}
	msg, err := testActConvertEncoding(track, map[string]any{}, false)
	if err != nil || !strings.Contains(msg, "→ UTF-8") {
		t.Fatalf("无 BOM UTF-16 应能转为 UTF-8：msg=%q err=%v", msg, err)
	}
	got, enc, err := ReadLrcText(p)
	if err != nil || !strings.EqualFold(enc, "utf-8") || !strings.Contains(got, "[00:01.00]你好世界") {
		t.Fatalf("UTF-16 转码后正文错误：enc=%q text=%q err=%v", enc, got, err)
	}

	// 解码出现替换符（孤立代理项）或 NUL 时必须拒绝写回，原文一个字节都不能动。
	badSurrogate := []byte{0xff, 0xfe, 0x00, 0xd8, 0x41, 0x00}
	pBad := writeLrcFile(t, dir, "bad.lrc", badSurrogate)
	if _, err := testActConvertEncoding(map[string]any{"lrc_path": pBad}, map[string]any{}, false); err == nil || !strings.Contains(err.Error(), "拒绝写回") {
		t.Fatalf("含替换符的解码结果应拒绝写回：%v", err)
	}
	after, _ := os.ReadFile(pBad)
	if string(after) != string(badSurrogate) {
		t.Fatal("拒绝写回时不应改动原文件")
	}

	badNUL := []byte{0xff, 0xfe, 0x00, 0x00, 0x41, 0x00}
	// 不能叫 nul.lrc：Windows 会把 NUL 当设备名，读回恒为空文件，测不到 NUL 拒绝分支。
	pNUL := writeLrcFile(t, dir, "badnul.lrc", badNUL)
	if _, err := testActConvertEncoding(map[string]any{"lrc_path": pNUL}, map[string]any{}, false); err == nil || !strings.Contains(err.Error(), "拒绝写回") {
		t.Fatalf("含 NUL 的解码结果应拒绝写回：%v", err)
	}
	after, _ = os.ReadFile(pNUL)
	if string(after) != string(badNUL) {
		t.Fatal("拒绝写回时不应改动含 NUL 的原文件")
	}
}

func TestActConvertEncodingReportsMissingAndNoChange(t *testing.T) {
	dir := fixTempDir(t)
	track := map[string]any{"lrc_path": filepath.Join(dir, "nope.lrc")}
	if _, err := testActConvertEncoding(track, map[string]any{}, false); err == nil {
		t.Fatal("歌词不存在时应报错")
	}

	p := writeLrcFile(t, dir, "utf8.lrc", []byte("[00:01.00]已经是 UTF-8"))
	msg, err := testActConvertEncoding(map[string]any{"lrc_path": p}, map[string]any{}, false)
	if !errors.Is(err, ErrNoChange) {
		t.Fatalf("已规范的 UTF-8 应返回 ErrNoChange，实际 msg=%q err=%v", msg, err)
	}
}

func TestActRepairTimelineDropsOutOfRangeLines(t *testing.T) {
	dir := fixTempDir(t)
	p := writeLrcFile(t, dir, "timeline.lrc", []byte(
		"[00:01.00]第一句\n[00:02.00]第二句\n[09:00.00]越界的尾行\n"))
	msg, err := testActRepairTimeline(map[string]any{"lrc_path": p, "duration": 180}, map[string]any{}, false)
	if err != nil {
		t.Fatalf("清理时间轴应成功：%v", err)
	}
	if !strings.Contains(msg, "时间轴清理") {
		t.Fatalf("文案异常：%q", msg)
	}
	body, _ := os.ReadFile(p)
	if strings.Contains(string(body), "越界的尾行") {
		t.Fatalf("超出时长的行应被清掉：%q", body)
	}
	if !strings.Contains(string(body), "第二句") {
		t.Fatalf("范围内的行不应被误删：%q", body)
	}
}

func TestActRepairTimelineRefusesDangerousResults(t *testing.T) {
	dir := fixTempDir(t)
	// 没有时间轴：直接提示重新下载，不写盘
	p := writeLrcFile(t, dir, "plain.lrc", []byte("只有正文，没有时间轴"))
	if _, err := testActRepairTimeline(map[string]any{"lrc_path": p}, map[string]any{}, false); err == nil ||
		!strings.Contains(err.Error(), "没有时间轴") {
		t.Fatalf("无时间轴应拒绝：%v", err)
	}

	// 时长明显偏小时，清理会把整份当越界删光：必须拒绝写回而不是留个空文件
	many := make([]string, 0, 10)
	for i := 0; i < 10; i++ {
		many = append(many, "[0"+(string(rune('0'+i)))+":00.00]第"+string(rune('0'+i))+"句")
	}
	p2 := writeLrcFile(t, dir, "short.lrc", []byte(strings.Join(many, "\n")))
	before, _ := os.ReadFile(p2)
	if _, err := testActRepairTimeline(map[string]any{"lrc_path": p2, "duration": 1}, map[string]any{}, false); err == nil {
		t.Fatal("清到空或不足一半时必须拒绝写回")
	}
	after, _ := os.ReadFile(p2)
	if string(after) != string(before) {
		t.Fatal("拒绝写回时原文件不能变")
	}
}

func TestActMergeBilingualMergesPairAndReportsNoChange(t *testing.T) {
	dir := fixTempDir(t)
	// 中英对的时间差必须小于 core.BilingualGap（0.45s），中文行还必须够长
	// （core.zhLine 要求 ≥3 个汉字），否则不会被认成一对
	p := writeLrcFile(t, dir, "bi.lrc", []byte(
		"[00:01.00]Hello\n[00:01.20]你好世界\n[00:02.00]World\n[00:02.20]美丽世界\n"))
	msg, err := testActMergeBilingual(map[string]any{"lrc_path": p}, map[string]any{}, false, "merge")
	if err != nil {
		t.Fatalf("双语整理应成功：%v", err)
	}
	if !strings.Contains(msg, "双语整理") {
		t.Fatalf("文案异常：%q", msg)
	}
	body, _ := os.ReadFile(p)
	if !strings.Contains(string(body), "Hello / 你好世界") {
		t.Fatalf("合并模式应把中英对写在同一行：%q", body)
	}
	if _, err := testActMergeBilingual(map[string]any{"lrc_path": p}, map[string]any{}, false, "merge"); !errors.Is(err, ErrNoChange) {
		t.Fatalf("已整理过的歌词应返回 ErrNoChange，实际 %v", err)
	}
}

func TestActMergeBilingualCountsAlreadyPairedLines(t *testing.T) {
	dir := fixTempDir(t)
	// 平台原样导出常见写法：中英两行**同一时间戳**（diff=0 → pair Kind="ok"）。
	// 在「合并」模式下这类对也要并成一行，不能因为 Kind 已经是 ok 就报「无需修改」。
	p := writeLrcFile(t, dir, "same.lrc", []byte(
		"[00:01.00]Hello\n[00:01.00]你好世界\n"))
	msg, err := testActMergeBilingual(map[string]any{"lrc_path": p}, map[string]any{}, false, "merge")
	if errors.Is(err, ErrNoChange) {
		t.Fatalf("同时间戳的中英对在合并模式下应被合并，实际报无需修改：%q", msg)
	}
	if err != nil {
		t.Fatalf("合并同时间戳对失败：%v", err)
	}
	body, _ := os.ReadFile(p)
	if !strings.Contains(string(body), "Hello / 你好世界") {
		t.Fatalf("同时间戳对未合并：%q", body)
	}
	// 交错模式（inter）下这种对本来就是规范写法，重复排一次不算改动
	if _, err := testActMergeBilingual(map[string]any{"lrc_path": p}, map[string]any{}, false, "inter"); err != nil && !errors.Is(err, ErrNoChange) {
		t.Fatalf("交错模式重排失败：%v", err)
	}
}

func TestActZhConvertSimplifiesAndDetectsNoChange(t *testing.T) {
	dir := fixTempDir(t)
	p := writeLrcFile(t, dir, "trad.lrc", []byte("[00:01.00]繁體歌詞測試"))
	msg, err := testActZhConvert(map[string]any{"lrc_path": p}, false, false)
	if err != nil {
		t.Fatalf("繁转简应成功：%v", err)
	}
	if !strings.Contains(msg, "繁转简") || !strings.Contains(msg, "已写回 UTF-8") {
		t.Fatalf("文案异常：%q", msg)
	}
	body, _ := os.ReadFile(p)
	if !strings.Contains(string(body), "繁体歌词") {
		t.Fatalf("繁转简结果不对：%q", body)
	}
	if _, err := testActZhConvert(map[string]any{"lrc_path": p}, false, false); !errors.Is(err, ErrNoChange) {
		t.Fatalf("已简体应返回 ErrNoChange，实际 %v", err)
	}
	// 缺文件 / 目录时报「没有可转换的歌词文件」
	if _, err := testActZhConvert(map[string]any{"lrc_path": filepath.Join(dir, "none.lrc")}, true, true); err == nil {
		t.Fatal("文件不存在时应报错")
	}
}

func TestRunActionWithOptionsDispatchAndDryRunPrefix(t *testing.T) {
	dir := fixTempDir(t)
	gbk := []byte{0xD6, 0xD0, 0xCE, 0xC4, 0xB2, 0xE2, 0xCA, 0xD4, 0xB8, 0xE8}
	p := writeLrcFile(t, dir, "d.lrc", append([]byte("[00:01.00]"), gbk...))

	// 预检：动作自己的文案不带「预检」时统一补前缀
	msg, err := testRunActionWithOptions(map[string]any{"lrc_path": p}, "convert_encoding", nil, true, core.LyricWriteOptions{})
	if err != nil {
		t.Fatalf("预检分发失败：%v", err)
	}
	if !strings.HasPrefix(msg, "预检（未写入）：") {
		t.Fatalf("预检文案应带前缀：%q", msg)
	}
	raw, _ := os.ReadFile(p)
	if string(raw[10:]) != string(gbk) {
		t.Fatal("预检不应写盘")
	}

	// 动作自己已经写了「预检」时不再重复加前缀
	tradPath := writeLrcFile(t, dir, "t.lrc", []byte("[00:01.00]繁體"))
	msg2, err := testRunActionWithOptions(map[string]any{"lrc_path": tradPath}, "to_simplified", nil, true, core.LyricWriteOptions{})
	if err != nil {
		t.Fatalf("简繁预检失败：%v", err)
	}
	if strings.HasPrefix(msg2, "预检（未写入）：") || !strings.Contains(msg2, "预检") {
		t.Fatalf("自带预检字样的文案不应重复加前缀：%q", msg2)
	}

	// issue 为 nil 时按空对象处理（动作不该因 nil map 崩）
	if _, err := testRunActionWithOptions(map[string]any{"lrc_path": filepath.Join(dir, "missing.lrc")}, "convert_encoding", nil, true, core.LyricWriteOptions{}); err == nil {
		t.Fatal("文件缺失时应报错而不是 panic")
	}

	// 未知动作必须明确报错，不能静默成功
	if _, err := testRunActionWithOptions(map[string]any{}, "no_such_action", nil, false, core.LyricWriteOptions{}); err == nil {
		t.Fatal("未知动作应返回错误")
	}
}

func TestSaveLyricWithOptionsWritesBacksUpAndGuards(t *testing.T) {
	dir := t.TempDir()
	allowMusicDirForTest(t, dir)
	song := filepath.Join(dir, "song.mp3")
	if err := os.WriteFile(song, []byte("fake audio"), 0o644); err != nil {
		t.Fatal(err)
	}
	track := map[string]any{"path": song}

	// 未指定 lrc_path 时按音频同目录同名推导
	path, lines, err := testSaveLyricWithOptions(track, "[00:01.00]第一句\n[00:02.00]第二句\n", false, core.LyricWriteOptions{})
	if err != nil {
		t.Fatalf("保存歌词失败：%v", err)
	}
	if filepath.Base(path) != "song.lrc" || !core.AbsEqual(path, filepath.Join(dir, "song.lrc")) {
		t.Fatalf("默认目标应为同目录 song.lrc，实际 %q", path)
	}
	if lines != 2 {
		t.Fatalf("行数应为 2，实际 %d", lines)
	}
	body, _ := os.ReadFile(path)
	if !strings.Contains(string(body), "第一句") {
		t.Fatalf("首次写入内容不对：%q", body)
	}
	if _, err := os.Stat(path + ".bak"); err == nil {
		t.Fatal("首次新建不该产生 .bak")
	}

	// 覆盖已有歌词前必须留底：用户手写的校对不能被自动补轴悄悄冲掉
	if _, _, err := testSaveLyricWithOptions(track, "[00:01.00]改写句\n", false, core.LyricWriteOptions{}); err != nil {
		t.Fatalf("二次保存失败：%v", err)
	}
	bak, err := os.ReadFile(path + ".bak")
	if err != nil || !strings.Contains(string(bak), "第一句") {
		t.Fatalf(".bak 应保存被覆盖前的歌词，实际 %q err=%v", bak, err)
	}
	// 内容完全一致时不覆盖备份（避免 .bak 被同一份内容反复冲掉）
	if _, _, err := testSaveLyricWithOptions(track, "[00:01.00]改写句\n", false, core.LyricWriteOptions{}); err != nil {
		t.Fatalf("重复保存失败：%v", err)
	}

	// 目标路径可由 track["lrc_path"] 指定
	other := writeLrcFile(t, dir, "other.lrc", []byte("[00:01.00]占位\n"))
	track2 := map[string]any{"path": song, "lrc_path": other}
	if got, _, err := testSaveLyricWithOptions(track2, "[00:01.00]指定目标\n", false, core.LyricWriteOptions{}); err != nil || !core.AbsEqual(got, other) {
		t.Fatalf("应写到 lrc_path 指定的文件，实际 %q err=%v", got, err)
	}

	// 没有时间轴/正文的候选必须拒绝，不能把用户歌词清空
	if _, _, err := testSaveLyricWithOptions(track, "纯文本没有时间轴\n", false, core.LyricWriteOptions{}); err == nil || !strings.Contains(err.Error(), "已拒绝写入") {
		t.Fatalf("无效候选应拒绝写入，实际 %v", err)
	}

	// 音乐目录外的路径一律拒绝（防止伪造 lrc_path 写任意文件）
	outside := filepath.Join(t.TempDir(), "evil.mp3")
	_ = os.WriteFile(outside, []byte("x"), 0o644)
	if _, _, err := testSaveLyricWithOptions(map[string]any{"path": outside}, "[00:01.00]越界\n", false, core.LyricWriteOptions{}); err == nil || !strings.Contains(err.Error(), "不在音乐目录内") {
		t.Fatalf("目录外路径应被拒绝，实际 %v", err)
	}

	// 预检不写盘
	bakPath := filepath.Join(dir, "dry.lrc")
	_ = os.WriteFile(bakPath, []byte("[00:01.00]旧\n"), 0o644)
	dry := map[string]any{"path": song, "lrc_path": bakPath}
	if got, _, err := testSaveLyricWithOptions(dry, "[00:01.00]预检新内容\n", true, core.LyricWriteOptions{}); err != nil || !core.AbsEqual(got, bakPath) {
		t.Fatalf("预检应返回目标路径，实际 %q err=%v", got, err)
	}
	if raw, _ := os.ReadFile(bakPath); !strings.Contains(string(raw), "旧") {
		t.Fatalf("预检不能写盘：%q", raw)
	}
}

func TestActAdoptNamedLrcRegistersOrphan(t *testing.T) {
	dir := t.TempDir()
	allowMusicDirForTest(t, dir)
	old := writeLrcFile(t, dir, "旧歌词.lrc", []byte("[00:01.00]旧\n"))
	target := writeLrcFile(t, dir, "规范歌词.lrc", []byte("[00:01.00]新\n"))
	track := map[string]any{"lrc_path": old}
	issue := map[string]any{"extra": map[string]any{"target_lrc": target}}

	// 预检：不改曲目字段，也不登记孤立歌词
	if msg, err := testActAdoptNamedLrc(track, issue, true); err != nil || !strings.Contains(msg, "改用同名歌词") {
		t.Fatalf("预检文案异常：%q err=%v", msg, err)
	}
	if core.Str(track["lrc_path"]) != old {
		t.Fatalf("预检不应改 lrc_path：%q", track["lrc_path"])
	}
	if orphansContain(old) {
		t.Fatal("预检不应登记孤立歌词")
	}

	// 真执行：指向新文件、旧文件保留、旧文件登记成孤立歌词
	if msg, err := testActAdoptNamedLrc(track, issue, false); err != nil || !strings.Contains(msg, "原文件保留") {
		t.Fatalf("改用同名歌词失败：%q err=%v", msg, err)
	}
	if !core.AbsEqual(core.Str(track["lrc_path"]), target) {
		t.Fatalf("lrc_path 未指向规范歌词：%q", track["lrc_path"])
	}
	if filepath.Base(core.Str(track["lrc_name"])) != "规范歌词.lrc" {
		t.Fatalf("lrc_name 未同步：%q", track["lrc_name"])
	}
	if _, err := os.Stat(old); err != nil {
		t.Fatalf("原文件不应被删除：%v", err)
	}
	if !orphansContain(old) {
		t.Fatal("旧歌词应登记进 orphan 列表，否则扫描前一直不出现在待配对里")
	}
	// 重复登记必须幂等
	addOrphanLrc(old)
	if n := orphansCount(old); n != 1 {
		t.Fatalf("同一路径只应登记一次，实际 %d 条", n)
	}
	// 不存在的文件不登记
	addOrphanLrc(filepath.Join(dir, "ghost.lrc"))
	if orphansContain(filepath.Join(dir, "ghost.lrc")) {
		t.Fatal("不存在的歌词不该登记")
	}

	// 缺 target / 目标已消失必须报错
	if _, err := testActAdoptNamedLrc(map[string]any{}, map[string]any{}, false); err == nil || !strings.Contains(err.Error(), "没有找到") {
		t.Fatalf("缺 target_lrc 应报错，实际 %v", err)
	}
	if _, err := testActAdoptNamedLrc(map[string]any{}, map[string]any{"extra": map[string]any{"target_lrc": filepath.Join(dir, "gone.lrc")}}, false); err == nil || !strings.Contains(err.Error(), "已不存在") {
		t.Fatalf("目标消失应报错，实际 %v", err)
	}
	// 目录外目标同样拒绝
	if _, err := testActAdoptNamedLrc(map[string]any{}, map[string]any{"extra": map[string]any{"target_lrc": filepath.Join(t.TempDir(), "x.lrc")}}, false); err == nil {
		t.Fatal("音乐目录外的目标应被拒绝")
	}
}

func orphansList() []string {
	var out []string
	store.DbRead(func(lib *model.Library) {
		out = append(out, lib.Orphans...)
	})
	return out
}

func orphansCount(p string) int {
	n := 0
	for _, s := range orphansList() {
		if core.AbsEqual(s, p) {
			n++
		}
	}
	return n
}

func orphansContain(p string) bool { return orphansCount(p) > 0 }

func TestWritePlaceholderCreatesWithoutOverwrite(t *testing.T) {
	dir := t.TempDir()
	allowMusicDirForTest(t, dir)
	song := filepath.Join(dir, "track01.mp3")
	_ = os.WriteFile(song, []byte("x"), 0o644)
	rec := map[string]any{"path": song, "title": "测试曲", "artist": "某人"}

	p := testWritePlaceholder(rec)
	if p == "" || filepath.Base(p) != "track01.lrc" {
		t.Fatalf("占位歌词应建在同目录同名 .lrc，实际 %q", p)
	}
	body, err := os.ReadFile(p)
	if err != nil || !strings.Contains(string(body), "测试曲") {
		t.Fatalf("占位歌词内容不对：%q err=%v", body, err)
	}
	// 已有非占位歌词时绝不覆盖（这是「批量自动写占位」的安全边界）
	lyricP := filepath.Join(dir, "track02.lrc")
	_ = os.WriteFile(lyricP, []byte("[00:01.00]用户自己放的歌词\n"), 0o644)
	p2 := testWritePlaceholder(map[string]any{"path": filepath.Join(dir, "track02.mp3")})
	if !core.AbsEqual(p2, lyricP) {
		t.Fatalf("应返回已存在的歌词路径，实际 %q", p2)
	}
	if raw, _ := os.ReadFile(lyricP); !strings.Contains(string(raw), "用户自己放的歌词") {
		t.Fatalf("非占位歌词被覆盖了：%q", raw)
	}
	// 路径为空时返回空串，不 panic
	if got := testWritePlaceholder(map[string]any{}); got != "" {
		t.Fatalf("空路径应返回空串，实际 %q", got)
	}
}

func TestActFixTagsBranches(t *testing.T) {
	dir := fixTempDir(t)
	song := filepath.Join(dir, "a.mp3")
	_ = os.WriteFile(song, []byte("x"), 0o644)
	track := map[string]any{"path": song, "name": "a.mp3", "album_id": "al1", "artist": "旧歌手", "album": "旧专辑", "tag_writable": true}

	// 字段缺失 / 非 artist|album → 必须报错，不能瞎写
	if _, err := testActFixTags(track, map[string]any{"extra": map[string]any{"field": "title"}}, false); err == nil || !strings.Contains(err.Error(), "标签字段") {
		t.Fatalf("非法字段应报错，实际 %v", err)
	}
	// 格式不支持写标签
	ro := map[string]any{"path": song, "tag_writable": false}
	if _, err := testActFixTags(ro, map[string]any{"extra": map[string]any{"field": "artist"}}, false); err == nil || !strings.Contains(err.Error(), "不支持写标签") {
		t.Fatalf("只读格式应报错，实际 %v", err)
	}
	// 没有平台刮削的专辑元数据 → 不许用文件夹名猜
	if _, err := testActFixTags(track, map[string]any{"extra": map[string]any{"field": "artist"}}, false); err == nil || !strings.Contains(err.Error(), "刮削") {
		t.Fatalf("缺专辑元数据应报错，实际 %v", err)
	}
	// 有真实标签：预检只出文案不写盘
	if err := store.DbChange(func(_ *model.Library, ch *store.Change) {
		ch.DropTable("albums")
		ch.SetAlbum("al1", codec.AlbumFromObj(map[string]any{"artist": "真歌手", "name": "真专辑"}))
	}); err != nil {
		t.Fatal(err)
	}
	msg, err := testActFixTags(track, map[string]any{"extra": map[string]any{"field": "artist"}}, true)
	if err != nil || !strings.Contains(msg, "预检") || !strings.Contains(msg, "真歌手") {
		t.Fatalf("预检文案异常：%q err=%v", msg, err)
	}
	// 当前值已与平台一致 → ErrNoChange
	same := map[string]any{"path": song, "name": "a.mp3", "album_id": "al1", "tag_writable": true}
	if _, err := testActFixTags(same, map[string]any{"extra": map[string]any{"field": "artist", "current": "真歌手"}}, false); !errors.Is(err, ErrNoChange) {
		t.Fatalf("已一致应返回 ErrNoChange，实际 %v", err)
	}
}

func TestActWriteInlineGuards(t *testing.T) {
	dir := t.TempDir()
	allowMusicDirForTest(t, dir)

	// 没有 .lrc → 报错
	if _, err := testActWriteInline(map[string]any{"path": filepath.Join(dir, "a.mp3")}, map[string]any{}, true); err == nil || !strings.Contains(err.Error(), "没有可写回") {
		t.Fatalf("缺 .lrc 应报错，实际 %v", err)
	}
	// 不支持的格式（比如 .m4a）要给出可操作的替代建议
	lrc := writeLrcFile(t, dir, "b.lrc", []byte("[00:01.00]词\n"))
	if _, err := testActWriteInline(map[string]any{"path": filepath.Join(dir, "b.m4a"), "lrc_path": lrc}, map[string]any{}, true); err == nil || !strings.Contains(err.Error(), "导出内嵌歌词") {
		t.Fatalf("不支持的格式应提示反向导出，实际 %v", err)
	}
	// 写内嵌会顶掉音频里已有的歌词：没勾确认必须拒绝
	mp3 := filepath.Join(dir, "b.mp3")
	_ = os.WriteFile(mp3, []byte("x"), 0o644)
	if _, err := testActWriteInline(map[string]any{"path": mp3, "lrc_path": lrc}, map[string]any{}, false); err == nil || !strings.Contains(err.Error(), "需要先确认") {
		t.Fatalf("未确认覆盖应拒绝，实际 %v", err)
	}
	// 预检：确认过了也只出文案
	msg, err := testActWriteInline(map[string]any{"path": mp3, "lrc_path": lrc}, map[string]any{"overwrite": true}, true)
	if err != nil || !strings.Contains(msg, "预检") {
		t.Fatalf("预检文案异常：%q err=%v", msg, err)
	}
	// extra 里的 overwrite 同样生效（两种入参写法都要认）
	if msg, err := testActWriteInline(map[string]any{"path": mp3, "lrc_path": lrc}, map[string]any{"extra": map[string]any{"overwrite": true}}, true); err != nil || !strings.Contains(msg, "唯一的 LYRICS") {
		t.Fatalf("extra.overwrite 未生效：%q err=%v", msg, err)
	}
}

func issueCodes(rec map[string]any) []string {
	var out []string
	for _, i := range scan.IssueList(codec.TrackFromObj(rec)) {
		out = append(out, i.Code)
	}
	return out
}

func hasIssue(rec map[string]any, code string) bool {
	for _, c := range issueCodes(rec) {
		if c == code {
			return true
		}
	}
	return false
}

func TestApplyManualRestoresFlags(t *testing.T) {
	dir := t.TempDir()
	allowMusicDirForTest(t, dir)

	// 空标记原样返回
	empty := map[string]any{"path": filepath.Join(dir, "e.mp3")}
	if rec := testApplyManual(empty, nil, map[string]any{}); len(testManualOf(rec)) != 0 {
		t.Fatalf("空标记不该写入 manual：%v", rec["manual"])
	}

	// 手动标记纯音乐：必须同时落下占位歌词，否则「纯音乐」会一直显示缺歌词
	song := filepath.Join(dir, "i.mp3")
	_ = os.WriteFile(song, []byte("x"), 0o644)
	rec := map[string]any{"path": song}
	rec = testApplyManual(rec, nil, map[string]any{"instrumental": true})
	if b, _ := rec["instrumental"].(bool); !b {
		t.Fatal("纯音乐标记未生效")
	}
	lp := core.Str(rec["lrc_path"])
	if lp == "" {
		t.Fatal("纯音乐应自动建占位歌词")
	}
	if body, err := os.ReadFile(lp); err != nil || !strings.Contains(string(body), "纯音乐") {
		t.Fatalf("占位歌词内容异常：%q err=%v", body, err)
	}

	// 非双语：签名一致才恢复标记
	lrc := writeLrcFile(t, dir, "n.lrc", []byte("[00:01.00]Hello\n[00:02.00]世界很美\n"))
	sig := FileSig(lrc)
	nb := map[string]any{"lrc_path": lrc}
	nb = testApplyManual(nb, map[string]any{"notbilingual": true, "notbilingual_sig": sig}, nil)
	if b, _ := nb["notbilingual"].(bool); !b {
		t.Fatal("签名一致时非双语标记应恢复")
	}
	if hasIssue(nb, "bilingual_unmerged") {
		t.Fatal("恢复非双语标记后应清掉双语未合并 issue")
	}
	// 歌词改过 → 标记失效并留下说明（不能继续骗用户「已确认非双语」）
	_ = os.WriteFile(lrc, []byte("[00:01.00]Hello\n[00:02.00]换了一句\n"), 0o644)
	nb2 := testApplyManual(map[string]any{"lrc_path": lrc}, map[string]any{"notbilingual": true, "notbilingual_sig": sig}, nil)
	if b, _ := nb2["notbilingual"].(bool); b {
		t.Fatal("歌词变了，非双语标记应失效")
	}
	if note := core.Str(nb2["notbilingual_note"]); !strings.Contains(note, "已变更") {
		t.Fatalf("失效应写说明，实际 %q", note)
	}
	if _, ok := testManualOf(nb2)["notbilingual"]; ok {
		t.Fatal("失效的标记应从 manual 里删掉，否则下次又会被恢复")
	}

	// 已处理（perfect）：同样按签名判定
	p2 := writeLrcFile(t, dir, "p.lrc", []byte("[00:01.00]词\n"))
	psig := FileSig(p2)
	perf := testApplyManual(map[string]any{"lrc_path": p2}, map[string]any{"perfect": true, "perfect_sig": psig}, nil)
	if b, _ := perf["perfect"].(bool); !b {
		t.Fatal("签名一致时「已处理」应恢复")
	}
	if len(issueCodes(perf)) != 0 {
		t.Fatalf("「已处理」应清空 issues，实际 %v", issueCodes(perf))
	}
	perf2 := testApplyManual(map[string]any{"lrc_path": p2}, map[string]any{"perfect": true, "perfect_sig": "stale"}, nil)
	if b, _ := perf2["perfect"].(bool); b {
		t.Fatal("签名不一致时「已处理」应失效")
	}
	if note := core.Str(perf2["perfect_note"]); !strings.Contains(note, "已变更") {
		t.Fatalf("失效应写说明，实际 %q", note)
	}
}

// 失效说明字段不能在重新标记/清除标记/恢复匹配后残留：否则会同时出现
// perfect=true 与“已失效”说明，还会让扫描合并误判整组状态失效。
func TestFlagNotesClearedWhenRemarkedOrRestored(t *testing.T) {
	dir := t.TempDir()
	lrc := writeLrcFile(t, dir, "note.lrc", []byte("[00:01.00]Hello\n[00:02.00]歌词\n"))
	sig := FileSig(lrc)

	// 重新标记已处理：清除 perfect_note
	rec := map[string]any{"lrc_path": lrc, "perfect_note": "歌词文件已变更，已处理标记自动失效"}
	if ok, code, _, _ := testSetFlag(rec, "perfect", true, false); !ok || code != "flag_perfect_set" {
		t.Fatalf("重新标记已处理失败：ok=%v code=%q", ok, code)
	}
	if _, has := rec["perfect_note"]; has {
		t.Fatalf("重新标记已处理后不应残留 perfect_note：%#v", rec)
	}
	// 清除已处理：同样清除 perfect_note
	rec["perfect_note"] = "旧说明"
	if ok, code, _, _ := testSetFlag(rec, "perfect", false, false); !ok || code != "flag_perfect_cleared" {
		t.Fatalf("清除已处理失败：ok=%v code=%q", ok, code)
	}
	if _, has := rec["perfect_note"]; has {
		t.Fatalf("清除已处理后不应残留 perfect_note：%#v", rec)
	}

	// 重新标记非双语：清除 notbilingual_note
	nb := map[string]any{"lrc_path": lrc, "notbilingual_note": "歌词文件已变更，「非双语」标记自动失效"}
	if ok, code, _, _ := testSetFlag(nb, "notbilingual", true, false); !ok || code != "flag_notbilingual_set" {
		t.Fatalf("重新标记非双语失败：ok=%v code=%q", ok, code)
	}
	if _, has := nb["notbilingual_note"]; has {
		t.Fatalf("重新标记非双语后不应残留 notbilingual_note：%#v", nb)
	}
	nb["notbilingual_note"] = "旧说明"
	if ok, code, _, _ := testSetFlag(nb, "notbilingual", false, false); !ok || code != "flag_notbilingual_cleared" {
		t.Fatalf("清除非双语失败：ok=%v code=%q", ok, code)
	}
	if _, has := nb["notbilingual_note"]; has {
		t.Fatalf("清除非双语后不应残留 notbilingual_note：%#v", nb)
	}

	// 指纹匹配恢复标记：同样清除旧说明
	restored := testApplyManual(map[string]any{"lrc_path": lrc, "perfect_note": "旧说明"}, map[string]any{
		"perfect": true, "perfect_sig": sig,
		"notbilingual": true, "notbilingual_sig": sig,
	}, nil)
	if b, _ := restored["perfect"].(bool); !b {
		t.Fatal("指纹一致时已处理标记应恢复")
	}
	if _, has := restored["perfect_note"]; has {
		t.Fatalf("恢复已处理标记后不应残留 perfect_note：%#v", restored)
	}
	if b, _ := restored["notbilingual"].(bool); !b {
		t.Fatal("指纹一致时非双语标记应恢复")
	}
	if _, has := restored["notbilingual_note"]; has {
		t.Fatalf("恢复非双语标记后不应残留 notbilingual_note：%#v", restored)
	}
}

func TestApplyVerdictAndCompare(t *testing.T) {
	dir := fixTempDir(t)
	lrc := writeLrcFile(t, dir, "v.lrc", []byte("[00:01.00]词\n"))
	sig := FileSig(lrc)

	// 没有核对结论 → 什么都不做
	if testApplyVerdict(map[string]any{}, "r1") {
		t.Fatal("没有结论时应返回 false")
	}
	rec := map[string]any{"lrc_path": lrc, "verify": map[string]any{"status": "wrong", "sig": sig, "rules": "r1", "detail": "整首对不上", "sim": 0.2, "source": "qq"}}
	if !testApplyVerdict(rec, "r1") {
		t.Fatal("结论有效时应挂回 lrc_wrong")
	}
	if !hasIssue(rec, "lrc_wrong") {
		t.Fatal("应挂回 lrc_wrong issue")
	}
	for _, i := range scan.IssueList(codec.TrackFromObj(rec)) {
		if i.Code == "lrc_wrong" && i.Level != "high" {
			t.Fatalf("wrong 结论应为 high，实际 %q", i.Level)
		}
	}
	// 规则版本变了 → 旧结论作废（不能拿上一版规则的结论继续判定）
	if testApplyVerdict(map[string]any{"lrc_path": lrc, "verify": map[string]any{"status": "wrong", "sig": sig, "rules": "r1"}}, "r2") {
		t.Fatal("规则不一致时结论应作废")
	}
	// 歌词改过 → 结论作废
	if testApplyVerdict(map[string]any{"lrc_path": lrc, "verify": map[string]any{"status": "wrong", "sig": "old", "rules": "r1"}}, "r1") {
		t.Fatal("签名不一致时结论应作废")
	}
	// status=ok → 清掉旧 issue 但不再挂回
	okRec := map[string]any{"lrc_path": lrc, "verify": map[string]any{"status": "ok", "sig": sig, "rules": "r1"}}
	okTrack := codec.TrackFromObj(okRec)
	scan.AddIssue(&okTrack, "lrc_wrong", "high", "旧结论", "replace_lyric", model.NoteParams{})
	okRec = codec.Obj(okTrack)
	if testApplyVerdict(okRec, "r1") {
		t.Fatal("status=ok 不该挂回 issue")
	}
	if hasIssue(okRec, "lrc_wrong") {
		t.Fatal("status=ok 应清掉旧的 lrc_wrong")
	}

	// 比对结论：doubt 才挂 lrc_axis_doubt
	cmp := map[string]any{"lrc_path": lrc, "compare": map[string]any{"verdict": "doubt", "sig": sig, "cov": 0.6, "source": "qq"}}
	if !testApplyCompare(cmp, "r1") || !hasIssue(cmp, "lrc_axis_doubt") {
		t.Fatal("doubt 应挂回 lrc_axis_doubt")
	}
	if testApplyCompare(map[string]any{"lrc_path": lrc, "compare": map[string]any{"verdict": "match", "sig": sig}}, "r1") {
		t.Fatal("非 doubt 结论不该挂回")
	}
	if testApplyCompare(map[string]any{"lrc_path": lrc, "compare": map[string]any{"verdict": "doubt", "sig": "old"}}, "r1") {
		t.Fatal("签名不一致时比对结论应作废")
	}
	if testApplyCompare(map[string]any{}, "r1") {
		t.Fatal("没有比对结论时应返回 false")
	}
}
