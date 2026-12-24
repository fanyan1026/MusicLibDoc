package core

// 歌词/文件名/编码这几个「底层纯函数」此前大量 0%：它们被 fix、scan、httpapi
// 间接调用，但本包自己的测试没碰过。这些函数决定了写盘前要不要拦、时间戳
// 会不会被写成 [00:60.00]、以及 GB18030 老歌词能不能正确解码。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestFmtTimeRounding(t *testing.T) {
	cases := []struct {
		sec  float64
		want string
	}{
		{0, "00:00.00"},
		{1.5, "00:01.50"},
		{59.999, "01:00.00"}, // 必须进位成 01:00 而不是非法的 00:60
		{60, "01:00.00"},
		{3599.99, "59:59.99"},
		{-3, "00:00.00"}, // 负数钳到 0
	}
	for _, c := range cases {
		if got := FmtTime(c.sec); got != c.want {
			t.Fatalf("FmtTime(%v)=%q，期望 %q", c.sec, got, c.want)
		}
	}
	if got := fmtTimePrecision(1.234, 0); got != "00:01" {
		t.Fatalf("0 位小数应不带小数，实际 %q", got)
	}
	if got := fmtTimePrecision(1.234, 3); got != "00:01.234" {
		t.Fatalf("3 位小数异常：%q", got)
	}
	if got := fmtTimePrecision(1.23, 9); got != "00:01.23" {
		t.Fatalf("非法精度应回落 2 位，实际 %q", got)
	}
}

func TestSafeFilenameAndCleanMeta(t *testing.T) {
	got := SafeFilename(`..\A/B:C*D?E"F<G>H|I`)
	for _, ch := range []string{"/", "\\", ":", "*", "?", "\"", "<", ">", "|"} {
		if strings.Contains(got, ch) {
			t.Fatalf("文件名残留非法字符 %q：%q", ch, got)
		}
	}
	if got := SafeFilename("   "); got != "untitled" {
		t.Fatalf("空名应回落 untitled，实际 %q", got)
	}
	if got := SafeFilename("  多  个  空格  "); got != "多 个 空格" {
		t.Fatalf("连续空格应折叠并 trim，实际 %q", got)
	}
	if got := CleanMeta("[开]场\r\n白"); got != "开场白" {
		t.Fatalf("方括号与换行应去掉，实际 %q", got)
	}
	// Windows 保留设备名（含带扩展名写法）必须转义，非设备名不受影响。
	for in, want := range map[string]string{
		"CON": "_CON", "con.txt": "_con.txt", "AUX": "_AUX", "NUL": "_NUL", "PRN": "_PRN",
		"COM1": "_COM1", "LPT9": "_LPT9", "COM10": "COM10", "console": "console", "COM1x": "COM1x",
	} {
		if got := SafeFilename(in); got != want {
			t.Fatalf("SafeFilename(%q)=%q，期望 %q", in, got, want)
		}
	}
	// 控制字符全部清掉；长名字按 UTF-8 边界截断到字节上限。
	if got := SafeFilename("a\x00b\x1fc\x7fd"); got != "abcd" {
		t.Fatalf("控制字符应被清掉，实际 %q", got)
	}
	long := SafeFilename(strings.Repeat("音", 100))
	if len(long) > maxSafeFilenameBytes || !utf8.ValidString(long) || len([]rune(long)) != maxSafeFilenameBytes/3 {
		t.Fatalf("长名字应按 UTF-8 边界截到上限内：bytes=%d valid=%v runes=%d", len(long), utf8.ValidString(long), len([]rune(long)))
	}
	if got := SafeFilename("  长名  "); got != "长名" {
		t.Fatalf("带空格的正常名字不应变化：%q", got)
	}
}

func TestMd5HexAndReadRaw(t *testing.T) {
	if got := Md5Hex([]byte("abc")); got != "900150983cd24fb0d6963f7d28e17f72" {
		t.Fatalf("md5 与已知值不符：%s", got)
	}
	dir := t.TempDir()
	p := filepath.Join(dir, "x.lrc")
	if err := os.WriteFile(p, []byte("[00:01.00]词"), 0o644); err != nil {
		t.Fatal(err)
	}
	raw, err := ReadRaw(p)
	if err != nil || string(raw) != "[00:01.00]词" {
		t.Fatalf("ReadRaw 应原样读出：%q err=%v", raw, err)
	}
	if _, err := ReadRaw(filepath.Join(dir, "none.lrc")); err == nil {
		t.Fatal("文件不存在应报错")
	}
}

func TestNormLineAndDuplicateLines(t *testing.T) {
	if got := NormLine("Hello"); got != "hello" {
		t.Fatalf("应统一小写：%q", got)
	}
	if got := NormLine("！！！"); got != "" {
		t.Fatalf("纯标点应归一为空：%q", got)
	}
	entries := []Entry{
		{Start: 1.0, Text: "重复句"},
		{Start: 1.05, Text: "重复句"},
		{Start: 5.0, Text: "重复句"},
		{Start: 6.0, Text: "不同句"},
	}
	dup := DuplicateLines(entries, 0.1)
	if len(dup) != 1 || dup[0].Start != 1.05 {
		t.Fatalf("只应认出时间差在容差内的那条重复，实际 %+v", dup)
	}
}

func TestCleanTimelineFiltersAndDedupes(t *testing.T) {
	p := ParseText("[00:01.00]第一句\n[00:01.00]第一句\n[00:05.00]第二句\n[09:00.00]超尾行\n")
	out := CleanTimeline(p, 180)
	if !strings.Contains(out, "第一句") || !strings.Contains(out, "第二句") {
		t.Fatalf("正常行应保留：%q", out)
	}
	if strings.Contains(out, "超尾行") {
		t.Fatalf("超出时长 +5s 的行应清掉：%q", out)
	}
	if n := strings.Count(out, "第一句"); n != 1 {
		t.Fatalf("同时间同文本的重复行应只留一条，实际 %d 条：%q", n, out)
	}
	// duration<=0：不做时长过滤，只去重
	out2 := CleanTimeline(ParseText("[00:01.00]甲\n[09:00.00]乙\n"), 0)
	if !strings.Contains(out2, "乙") {
		t.Fatalf("未给时长时不该按时间丢行：%q", out2)
	}
}

func TestNormalizeTextAndFoldOffset(t *testing.T) {
	// 控制符清掉，换行风格保留
	if got := NormalizeText("a\x00b\r\nc"); got != "ab\r\nc" {
		t.Fatalf("控制符应清掉且保留 CRLF，实际 %q", got)
	}
	if got := NormalizeText("a\rb"); got != "a\rb" {
		t.Fatalf("纯 CR 文件应保持 CR，实际 %q", got)
	}
	if got := NormalizeText("a\tb"); got != "a\tb" {
		t.Fatalf("制表符应保留，实际 %q", got)
	}

	// 偏移直接写进时间戳，文件里不留 offset 标签
	out := FoldLRCOffset("[ti:标题]\n[00:01.00]词", 500)
	if strings.Contains(out, "[offset:") || !strings.Contains(out, "[00:01.50]词") {
		t.Fatalf("偏移应折进时间戳：%q", out)
	}
	// 已有 offset 时是相对当前生效时间叠加本次增量，不是覆盖成绝对目标值
	out2 := FoldLRCOffset("[offset:100]\n[00:01.00]词", 200)
	if strings.Contains(out2, "[offset:") || !strings.Contains(out2, "[00:01.30]词") {
		t.Fatalf("已有 offset 应叠加本次增量并删除：%q", out2)
	}
	// offset=0：把文件现有 offset 折进时间戳后清掉标签，不能直接丢偏移
	out3 := FoldLRCOffset("[offset:100]\n[00:01.00]词", 0)
	if strings.Contains(out3, "[offset:") || !strings.Contains(out3, "[00:01.10]词") {
		t.Fatalf("offset=0 应折算已有 offset 后清掉标签：%q", out3)
	}
}

func TestHasEffectiveLyricText(t *testing.T) {
	if HasEffectiveLyricText("[ti:只有抬头]\n[ar:某人]") {
		t.Fatal("只有抬头不算有效歌词")
	}
	if HasEffectiveLyricText("[00:01.00]") {
		t.Fatal("只有时间轴没有正文不算有效歌词")
	}
	if !HasEffectiveLyricText("[00:01.00]一句歌词") {
		t.Fatal("有时间轴和正文应算有效")
	}
}

func TestDetectEncodingVariants(t *testing.T) {
	info := DetectEncoding([]byte("[00:01.00]你好"))
	if info.Encoding != "utf-8" || info.NeedsConvert {
		t.Fatalf("纯 UTF-8 判断错误：%+v", info)
	}
	info = DetectEncoding([]byte("\xEF\xBB\xBF[00:01.00]你好"))
	if info.Encoding != "utf-8-sig" || !info.NeedsConvert || !strings.HasPrefix(info.Text, "[00:01.00]") {
		t.Fatalf("UTF-8 BOM 应剥掉 BOM：%+v", info)
	}
	info = DetectEncoding([]byte("\xFF\xFE" + string([]byte{0x5D, 0x00, 0x26, 0x00})))
	if info.Encoding != "utf-16-le(BOM)" {
		t.Fatalf("UTF-16LE 应识别：%+v", info)
	}
	info = DetectEncoding([]byte("\xFE\xFF" + string([]byte{0x00, 0x5D, 0x00, 0x26})))
	if info.Encoding != "utf-16-be(BOM)" {
		t.Fatalf("UTF-16BE 应识别：%+v", info)
	}
	// GBK 字节（不为合法 UTF-8）应走 gb18030 分支
	gbk := []byte{0xD6, 0xD0, 0xCE, 0xC4, 0xB2, 0xE2, 0xCA, 0xD4}
	info = DetectEncoding(gbk)
	if info.Encoding != "gb18030" {
		t.Fatalf("GBK 应识别为 gb18030（小写），实际 %+v", info)
	}
	if !strings.Contains(info.Text, "中文测试") {
		t.Fatalf("GBK 解码结果异常：%q", info.Text)
	}
}

func TestDecodeWithAndUTF16(t *testing.T) {
	gbk := []byte{0xD6, 0xD0, 0xCE, 0xC4}
	if s, ok := DecodeWith(gbk, "gb18030"); !ok || !strings.Contains(s, "中文") {
		t.Fatalf("gb18030 解码失败：%q ok=%v", s, ok)
	}
	if _, ok := DecodeWith(gbk, "utf-8"); ok {
		t.Fatal("未知编码应返回 false，交给上层按 UTF-8 处理")
	}
	// 奇数长度：最后一个字节丢弃，不 panic
	if s := DecodeUTF16([]byte{0x5D, 0x00, 0x26}, true); s != "]" {
		t.Fatalf("UTF-16LE 奇数长度应丢弃末字节，实际 %q", s)
	}
	if s := DecodeUTF16([]byte{0x5D, 0x00, 0x26, 0x00}, true); s != "]&" {
		t.Fatalf("UTF-16LE 解码异常：%q", s)
	}
	if s := DecodeUTF16([]byte{0x00, 0x5D}, false); s != "]" {
		t.Fatalf("UTF-16BE 解码异常：%q", s)
	}
}

func TestLineKindHelpers(t *testing.T) {
	if !zhLine("我们的时光") {
		t.Fatal("整行汉字应判为中文行")
	}
	if zhLine("你好") {
		t.Fatal("少于 3 个汉字不该当中文行（避免把 'OK 好' 之类误判）")
	}
	if !zhLine("我们的时光 oh oh") {
		t.Fatal("中文行里少量英文语气词仍算中文行")
	}
	if zhLine("我们的时光 beautiful nightmare forever") {
		t.Fatal("混了大段不同英文的不该算中文行")
	}
	if !enLine("Hello world") || enLine("Hello 世界") {
		t.Fatal("英文行判定错误")
	}
	if !cjkOnly("我们的时光") || cjkOnly("我们的时光 oh") {
		t.Fatal("纯中文判定错误")
	}
	if !latinOnly("Hello") || latinOnly("Hello 世界") {
		t.Fatal("纯拉丁判定错误")
	}
	if !isMeaningfulLatin("we are the champions") {
		t.Fatal("正常英文歌词应算有内容")
	}
	if isMeaningfulLatin("oh oh yeah yeah") {
		t.Fatal("纯语气词不该算有内容")
	}
	if MaxInt(3, 5) != 5 || MaxInt(5, 3) != 5 {
		t.Fatal("MaxInt 错误")
	}
}

func TestBilingualModeHelpers(t *testing.T) {
	cases := map[string]string{"inter": "inter", "merge": "merge", "std": "std", "weird": "std", "": "std"}
	for in, want := range cases {
		if got := NormalizeBiMode(in); got != want {
			t.Fatalf("NormalizeBiMode(%q)=%q，期望 %q", in, got, want)
		}
	}
	if normalizeZhMode("t2s") != "t2s" || normalizeZhMode("s2t") != "s2t" || normalizeZhMode("bogus") != "off" {
		t.Fatal("简繁模式归一错误")
	}
	if BilingualModeLabel("inter") != "交错（英文上、中文下）" {
		t.Fatal("inter 标签文案变了")
	}
	if BilingualModeLabel("merge") != "合并（英文 / 中文同一行）" {
		t.Fatal("merge 标签文案变了")
	}
	if BilingualModeLabel("") != "标准（平台原样）" {
		t.Fatal("默认标签文案变了")
	}
}
