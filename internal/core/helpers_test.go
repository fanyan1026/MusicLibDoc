package core

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestTruncateUTF8BytesStaysOnRuneBoundary(t *testing.T) {
	if got := TruncateUTF8Bytes("short", 10); got != "short" {
		t.Fatalf("未超限不应改动：%q", got)
	}
	long := strings.Repeat("中", 200)
	got := TruncateUTF8Bytes(long, 100)
	if !utf8.ValidString(got) || !strings.HasSuffix(got, "…") {
		t.Fatalf("截断后应是合法 UTF-8 且带省略号：%q", got)
	}
	if len(got) > 103 {
		t.Fatalf("截断结果超过 100 字节 + 省略号：%d", len(got))
	}
	if got := TruncateUTF8Bytes("abc", 0); got != "" {
		t.Fatalf("max<=0 应返回空串：%q", got)
	}
}

func TestVerifySongKeyDropsBracketSuffix(t *testing.T) {
	cases := []struct{ title, want string }{
		{"Song (Taylor's Version)", "song"},
		{"Song（伴奏）", "song"},
		{"夜曲【Live】", "夜曲"},
		{"Hello, World!", "helloworld"},
		{"  Plain  ", "plain"},
		// 整串都是括注时没有可用主体，只能回退，去掉括注后为空。
		{"（伴奏）", ""},
	}
	for _, c := range cases {
		if got := VerifySongKey(c.title); got != c.want {
			t.Errorf("VerifySongKey(%q) = %q，期望 %q", c.title, got, c.want)
		}
	}
}

func TestAsListOnlyAcceptsJSONArray(t *testing.T) {
	if got := AsList([]interface{}{1, "a"}); len(got) != 2 || got[0] != 1 {
		t.Fatalf("AsList 数组解析错误：%#v", got)
	}
	for _, v := range []interface{}{nil, "x", []string{"a"}, 3} {
		if got := AsList(v); got != nil {
			t.Errorf("AsList(%#v) 应为 nil，得到 %#v", v, got)
		}
	}
}

func TestCopyObjIsShallow(t *testing.T) {
	inner := map[string]any{"b": "c"}
	src := map[string]any{"a": inner, "n": 1}
	cp := CopyObj(src)
	cp["n"] = 2
	if src["n"] != 1 {
		t.Fatalf("CopyObj 修改顶层不应影响源：%#v", src)
	}
	// 浅拷贝：嵌套对象仍是同一份，文档里明确说这是为了规避 map 并发写。
	cp["a"].(map[string]any)["b"] = "changed"
	if inner["b"] != "changed" {
		t.Fatalf("CopyObj 不应深拷贝嵌套对象：%#v", inner)
	}
	if CopyObj(nil) != nil {
		t.Fatal("CopyObj(nil) 应返回 nil")
	}
}

func TestCloneObjIsDeep(t *testing.T) {
	src := map[string]any{"a": map[string]any{"b": "c"}, "list": []interface{}{"x"}}
	clone := CloneObj(src)
	clone["a"].(map[string]any)["b"] = "changed"
	clone["list"].([]interface{})[0] = "y"
	if src["a"].(map[string]any)["b"] != "c" || src["list"].([]interface{})[0] != "x" {
		t.Fatalf("CloneObj 应深拷贝：%#v", src)
	}
	if CloneObj(nil) != nil {
		t.Fatal("CloneObj(nil) 应返回 nil")
	}
}

func TestCloneObjDeepNestedTyped(t *testing.T) {
	inner := map[string]any{"name": "专辑"}
	src := map[string]any{
		"obj":      inner,
		"list":     []map[string]any{{"name": "曲目"}},
		"strings":  []string{"a", "b"},
		"strmap":   map[string]string{"k": "v"},
		"ints":     []int{1, 2},
		"nested":   []interface{}{map[string]any{"x": []interface{}{"1"}}},
		"nilmap":   map[string]any(nil),
		"nilSlice": []interface{}(nil),
	}
	clone := CloneObj(src)
	// 新实现必须保持与旧 JSON 往返完全一致的通用类型形态：
	// 调用方/测试按 []interface{}、map[string]interface{}、float64 解包。
	b, err := json.Marshal(src)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var want map[string]any
	if err := json.Unmarshal(b, &want); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !reflect.DeepEqual(clone, want) {
		t.Fatalf("CloneObj 结果应与 JSON 往返一致\n got=%#v\nwant=%#v", clone, want)
	}
	clone["obj"].(map[string]any)["name"] = "改"
	clone["list"].([]interface{})[0].(map[string]any)["name"] = "改"
	clone["strings"].([]interface{})[0] = "改"
	clone["strmap"].(map[string]any)["k"] = "改"
	clone["ints"].([]interface{})[0] = 9.0
	clone["nested"].([]interface{})[0].(map[string]any)["x"].([]interface{})[0] = "改"
	if inner["name"] != "专辑" {
		t.Fatalf("嵌套 map 未深拷贝：%#v", inner)
	}
	if src["list"].([]map[string]any)[0]["name"] != "曲目" || src["strings"].([]string)[0] != "a" ||
		src["strmap"].(map[string]string)["k"] != "v" || src["ints"].([]int)[0] != 1 ||
		src["nested"].([]interface{})[0].(map[string]any)["x"].([]interface{})[0] != "1" {
		t.Fatalf("嵌套容器未深拷贝：%#v", src)
	}
	if clone["nilmap"] != nil {
		t.Fatal("nil map 应按 JSON 往返归一成 nil")
	}
	if clone["nilSlice"] != nil {
		t.Fatal("nil slice 应按 JSON 往返归一成 nil")
	}
}

func TestAbsEqualCaseSensitivityPerPlatform(t *testing.T) {
	dir := t.TempDir()
	a := filepath.Join(dir, "Music", "Album")
	b := filepath.Join(dir, "music", "album")
	wantEqual := runtime.GOOS == "windows"
	if got := AbsEqual(a, b); got != wantEqual {
		t.Fatalf("AbsEqual 大小写语义不符（%s 期望 %v，实际 %v）：%q vs %q", runtime.GOOS, wantEqual, got, a, b)
	}
	if !AbsEqual(a, a) {
		t.Fatalf("同一路径应相等：%q", a)
	}
	if AbsEqual(a, filepath.Join(dir, "Music2", "Album")) {
		t.Fatal("不同目录不应相等（/music2 不能匹配 /music）")
	}
}

// 不同名字的硬链接虽然 inode 相同，但属于不同路径条目，不能被当作同一路径。
func TestSamePathDoesNotTreatHardlinksAsSamePath(t *testing.T) {
	dir := t.TempDir()
	a := filepath.Join(dir, "track-a.flac")
	b := filepath.Join(dir, "track-b.flac")
	if err := os.WriteFile(a, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(a, b); err != nil {
		t.Skipf("当前文件系统不支持硬链接：%v", err)
	}
	if SamePath(a, b) || AbsEqual(a, b) {
		t.Fatal("不同名字的硬链接不应被判为同一路径")
	}
	if !SamePath(a, a) || !AbsEqual(a, a) {
		t.Fatal("同一路径必须相等")
	}
}

// 前缀判断按路径组件，不能把同级 /lib2 当成 /lib 的子目录。
func TestPathHasPrefixUsesComponents(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "lib")
	if !PathHasPrefix(filepath.Join(dir, "sub", "x.flac"), dir) {
		t.Fatal("子目录内路径应命中前缀")
	}
	if PathHasPrefix(dir, dir) {
		t.Fatal("相等路径不算严格前缀")
	}
	if PathHasPrefix(dir+"2", dir) || PathHasPrefix(filepath.Join(root, "lib2", "x"), dir) {
		t.Fatal("名字只共享字面前缀的目录不能命中")
	}
}

func TestNumOrConvertsKnownTypes(t *testing.T) {
	if got := NumOr(float64(1.5), 9); got != 1.5 {
		t.Errorf("float64 应原样返回，得到 %v", got)
	}
	if got := NumOr(3, 9); got != 3 {
		t.Errorf("int 应转 float64，得到 %v", got)
	}
	if got := NumOr(int64(1700000000), 9); got != 1700000000 {
		t.Errorf("int64 应转 float64，得到 %v", got)
	}
	if got := NumOr(json.Number("2.25"), 9); got != 2.25 {
		t.Errorf("json.Number 应解析，得到 %v", got)
	}
	if got := NumOr("3", 9); got != 9 {
		t.Errorf("字符串不在支持下，应回退默认值，得到 %v", got)
	}
	if got := NumOr(nil, 9); got != 9 {
		t.Errorf("nil 应回退默认值，得到 %v", got)
	}
}

func TestStrFormatsConfigValues(t *testing.T) {
	cases := []struct {
		in   interface{}
		want string
	}{
		{"text", "text"},
		{nil, ""},
		{float64(3), "3"},
		{float64(1.5), "1.5"},
		{float64(1.25), "1.25"},
		{float64(2.0000), "2"},
		{true, "true"},
		{false, "false"},
		{json.Number("1.50"), "1.50"},
		{[]int{1, 2}, "[1 2]"},
	}
	for _, c := range cases {
		if got := Str(c.in); got != c.want {
			t.Errorf("Str(%#v) = %q，期望 %q", c.in, got, c.want)
		}
	}
}

func TestOrDefaultAndCfgAccessors(t *testing.T) {
	if got := OrDefault("", "x"); got != "x" {
		t.Errorf("空串应回退，得到 %q", got)
	}
	if got := OrDefault("y", "x"); got != "y" {
		t.Errorf("非空串应原样返回，得到 %q", got)
	}

	cfg := map[string]any{"s": "v", "i": float64(3.9), "n": json.Number("7"), "bad": "not-a-number", "nil": nil}
	if got := CfgStr(cfg, "s"); got != "v" {
		t.Errorf("CfgStr = %q，期望 v", got)
	}
	for _, key := range []string{"missing", "i", "nil"} {
		if got := CfgStr(cfg, key); got != "" {
			t.Errorf("CfgStr(%q) 应返回空串，得到 %q", key, got)
		}
	}
	// CfgInt 对小数直接截断，不做四舍五入。
	if got := CfgInt(cfg, "i"); got != 3 {
		t.Errorf("CfgInt 应截断小数，得到 %d", got)
	}
	if got := CfgInt(cfg, "n"); got != 7 {
		t.Errorf("CfgInt 应解析 json.Number，得到 %d", got)
	}
	if got := CfgInt(cfg, "bad"); got != 0 {
		t.Errorf("无法解析时应返回 0，得到 %d", got)
	}
	if got := CfgInt(cfg, "missing"); got != 0 {
		t.Errorf("缺失 key 应返回 0，得到 %d", got)
	}
	if got := CfgInt(map[string]any{"i": 5}, "i"); got != 5 {
		t.Errorf("CfgInt 应支持 int，得到 %d", got)
	}
}

func TestParseStringListNormalizes(t *testing.T) {
	cases := []struct {
		in   interface{}
		want []string
	}{
		{[]interface{}{"a", 1, "b"}, []string{"a", "b"}},
		{[]string{"x", "y"}, []string{"x", "y"}},
		{"solo", []string{"solo"}},
		{"", nil},
		{42, nil},
		{nil, nil},
	}
	for _, c := range cases {
		got := ParseStringList(c.in)
		if len(got) != len(c.want) {
			t.Errorf("ParseStringList(%#v) = %#v，期望 %#v", c.in, got, c.want)
			continue
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Errorf("ParseStringList(%#v) = %#v，期望 %#v", c.in, got, c.want)
				break
			}
		}
	}
}

func TestLrcNameOfReturnsBaseName(t *testing.T) {
	if got := LrcNameOf(""); got != "" {
		t.Errorf("空路径应返回空串，得到 %q", got)
	}
	p := filepath.Join("music", "Album", "01 - Song.lrc")
	if got := LrcNameOf(p); got != "01 - Song.lrc" {
		t.Errorf("LrcNameOf = %q，期望文件名", got)
	}
	if got := LrcNameOf("a"); got != "a" {
		t.Errorf("无分隔符时应原样返回，得到 %q", got)
	}
}

func TestMathRoundRoundsHalfUp(t *testing.T) {
	cases := []struct {
		v    float64
		n    int
		want float64
	}{
		{2.345, 2, 2.35},
		{1.2345, 3, 1.235},
		{2.5, 0, 3},
		{2.4, 0, 2},
		{1.0, 2, 1.0},
	}
	for _, c := range cases {
		if got := MathRound(c.v, c.n); math.Abs(got-c.want) > 1e-9 {
			t.Errorf("MathRound(%v, %d) = %v，期望 %v", c.v, c.n, got, c.want)
		}
	}
}

func TestTruthyNormalizesConfigSwitches(t *testing.T) {
	cases := []struct {
		in   interface{}
		want bool
	}{
		{true, true},
		{false, false},
		{"true", true},
		{"TRUE", true},
		{" TRUE ", true},
		{"1", true},
		{"on", true},
		{" ON ", true},
		{"yes", true},
		{" YES ", true},
		{"2", false},
		{"maybe", false},
		{float64(1), true},
		{float64(0), false},
		{1, true},
		{0, false},
		{nil, false},
		{[]interface{}{}, false},
	}
	for _, c := range cases {
		if got := Truthy(c.in); got != c.want {
			t.Errorf("Truthy(%#v) = %v，期望 %v", c.in, got, c.want)
		}
	}
}

func TestToAnySliceWrapStrings(t *testing.T) {
	got := ToAnySlice([]string{"a", "b"})
	if len(got) != 2 || got[0] != "a" || got[1] != "b" {
		t.Fatalf("ToAnySlice = %#v", got)
	}
	if empty := ToAnySlice(nil); len(empty) != 0 || empty == nil {
		t.Fatalf("nil 应转成空切片而不是 nil：%#v", empty)
	}
}

func TestLooksLikeImageByMagicBytes(t *testing.T) {
	jpeg := []byte("\xff\xd8\xff\xe0\x00\x10JFIF")
	png := []byte("\x89PNG\r\n\x1a\n\x00") // 8 字节头 + 1 字节数据
	gif := []byte("GIF89a")
	webp := []byte("RIFF\x24\x00\x00\x00WEBP\x00")
	text := []byte("this is not an image")

	for name, b := range map[string][]byte{"jpeg": jpeg, "png": png, "gif": gif, "webp": webp} {
		if !LooksLikeImage(b) {
			t.Errorf("%s 头应被识别为图片", name)
		}
	}
	if LooksLikeImage(text) {
		t.Error("纯文本不应被识别为图片")
	}
	if LooksLikeImage([]byte("\xff\xd8")) {
		t.Error("长度不足 4 字节应返回 false")
	}
	if LooksLikeImage(nil) {
		t.Error("nil 应返回 false")
	}
	// 只有头 8 字节的 PNG 签名在现有实现里不够（要求 len > 8），
	// 这里用真实文件头加数据来验证，避免把边界写成偶发通过。
	if !LooksLikeImage([]byte("\x89PNG\r\n\x1a\n\x00\x00")) {
		t.Error("PNG 签名 + 数据应被识别")
	}
}
