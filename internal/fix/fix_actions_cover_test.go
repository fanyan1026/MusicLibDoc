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

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func fixTempDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("TRIM_PKGVAR", dir)
	store.InitPathsForTest()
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
	track := Obj{"lrc_path": p}

	msg, err := ActConvertEncoding(track, Obj{}, true)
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

	if _, err := ActConvertEncoding(track, Obj{}, false); err != nil {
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

func TestActConvertEncodingReportsMissingAndNoChange(t *testing.T) {
	dir := fixTempDir(t)
	track := Obj{"lrc_path": filepath.Join(dir, "nope.lrc")}
	if _, err := ActConvertEncoding(track, Obj{}, false); err == nil {
		t.Fatal("歌词不存在时应报错")
	}

	p := writeLrcFile(t, dir, "utf8.lrc", []byte("[00:01.00]已经是 UTF-8"))
	msg, err := ActConvertEncoding(Obj{"lrc_path": p}, Obj{}, false)
	if !errors.Is(err, ErrNoChange) {
		t.Fatalf("已规范的 UTF-8 应返回 ErrNoChange，实际 msg=%q err=%v", msg, err)
	}
}

func TestActRepairTimelineDropsOutOfRangeLines(t *testing.T) {
	dir := fixTempDir(t)
	p := writeLrcFile(t, dir, "timeline.lrc", []byte(
		"[00:01.00]第一句\n[00:02.00]第二句\n[09:00.00]越界的尾行\n"))
	msg, err := ActRepairTimeline(Obj{"lrc_path": p, "duration": 180}, Obj{}, false)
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
	if _, err := ActRepairTimeline(Obj{"lrc_path": p}, Obj{}, false); err == nil ||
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
	if _, err := ActRepairTimeline(Obj{"lrc_path": p2, "duration": 1}, Obj{}, false); err == nil {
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
	msg, err := ActMergeBilingual(Obj{"lrc_path": p}, Obj{}, false, "merge")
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
	if _, err := ActMergeBilingual(Obj{"lrc_path": p}, Obj{}, false, "merge"); !errors.Is(err, ErrNoChange) {
		t.Fatalf("已整理过的歌词应返回 ErrNoChange，实际 %v", err)
	}
}

func TestActMergeBilingualCountsAlreadyPairedLines(t *testing.T) {
	dir := fixTempDir(t)
	// 平台原样导出常见写法：中英两行**同一时间戳**（diff=0 → pair Kind="ok"）。
	// 在「合并」模式下这类对也要并成一行，不能因为 Kind 已经是 ok 就报「无需修改」。
	p := writeLrcFile(t, dir, "same.lrc", []byte(
		"[00:01.00]Hello\n[00:01.00]你好世界\n"))
	msg, err := ActMergeBilingual(Obj{"lrc_path": p}, Obj{}, false, "merge")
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
	if _, err := ActMergeBilingual(Obj{"lrc_path": p}, Obj{}, false, "inter"); err != nil && !errors.Is(err, ErrNoChange) {
		t.Fatalf("交错模式重排失败：%v", err)
	}
}

func TestActZhConvertSimplifiesAndDetectsNoChange(t *testing.T) {
	dir := fixTempDir(t)
	p := writeLrcFile(t, dir, "trad.lrc", []byte("[00:01.00]繁體歌詞測試"))
	msg, err := ActZhConvert(Obj{"lrc_path": p}, false, false)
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
	if _, err := ActZhConvert(Obj{"lrc_path": p}, false, false); !errors.Is(err, ErrNoChange) {
		t.Fatalf("已简体应返回 ErrNoChange，实际 %v", err)
	}
	// 缺文件 / 目录时报「没有可转换的歌词文件」
	if _, err := ActZhConvert(Obj{"lrc_path": filepath.Join(dir, "none.lrc")}, true, true); err == nil {
		t.Fatal("文件不存在时应报错")
	}
}

func TestRunActionWithOptionsDispatchAndDryRunPrefix(t *testing.T) {
	dir := fixTempDir(t)
	gbk := []byte{0xD6, 0xD0, 0xCE, 0xC4, 0xB2, 0xE2, 0xCA, 0xD4, 0xB8, 0xE8}
	p := writeLrcFile(t, dir, "d.lrc", append([]byte("[00:01.00]"), gbk...))

	// 预检：动作自己的文案不带「预检」时统一补前缀
	msg, err := RunActionWithOptions(Obj{"lrc_path": p}, "convert_encoding", nil, true, core.LyricWriteOptions{})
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
	msg2, err := RunActionWithOptions(Obj{"lrc_path": tradPath}, "to_simplified", nil, true, core.LyricWriteOptions{})
	if err != nil {
		t.Fatalf("简繁预检失败：%v", err)
	}
	if strings.HasPrefix(msg2, "预检（未写入）：") || !strings.Contains(msg2, "预检") {
		t.Fatalf("自带预检字样的文案不应重复加前缀：%q", msg2)
	}

	// issue 为 nil 时按空对象处理（动作不该因 nil map 崩）
	if _, err := RunActionWithOptions(Obj{"lrc_path": filepath.Join(dir, "missing.lrc")}, "convert_encoding", nil, true, core.LyricWriteOptions{}); err == nil {
		t.Fatal("文件缺失时应报错而不是 panic")
	}

	// 未知动作必须明确报错，不能静默成功
	if _, err := RunActionWithOptions(Obj{}, "no_such_action", nil, false, core.LyricWriteOptions{}); err == nil {
		t.Fatal("未知动作应返回错误")
	}
}
