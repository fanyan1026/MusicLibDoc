package provider

import (
	"encoding/base64"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/artistkey"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

func TestProviderOnAndCookie(t *testing.T) {
	if !ProviderOn(runtimeFromObj(map[string]any{}), "netease") {
		t.Fatal("未配置 providers 时应默认开启")
	}
	cfg := runtimeFromObj(map[string]any{"providers": map[string]any{"netease": false}})
	if ProviderOn(cfg, "netease") {
		t.Fatal("显式关闭的源不应开启")
	}
	if !ProviderOn(cfg, "qq") {
		t.Fatal("未单独配置的源应默认开启")
	}
	lr := runtimeFromObj(map[string]any{"providers": map[string]any{}, "lrclib": map[string]any{"enabled": false}})
	if ProviderOn(lr, "lrclib") {
		t.Fatal("lrclib.enabled=false 应关闭")
	}
	if got := ProviderCookie(runtimeFromObj(map[string]any{}), "qq"); got != "" {
		t.Fatalf("无 Cookie 配置应返回空：%q", got)
	}
	if got := ProviderCookie(runtimeFromObj(map[string]any{"cookies": map[string]any{"qq": "a=1"}}), "qq"); got != "a=1" {
		t.Fatalf("Cookie=%q", got)
	}
}

func TestMergeTranslationMultiTimestampAndCount(t *testing.T) {
	lyric := "[00:10]Chorus\n[00:30]Verse\n[01:20]Chorus"
	trans := "[00:10][01:20]副歌\n[00:30]主歌\n[00:99]无效行"
	out, n := MergeTranslationCount(lyric, trans)
	if n != 3 {
		t.Fatalf("应实际插入 3 行译文（副歌两处 + 主歌一处），实际 %d\n%s", n, out)
	}
	if strings.Count(out, "副歌") != 2 || strings.Count(out, "主歌") != 1 {
		t.Fatalf("多时间戳译文应对位到各行、无效时间戳不应插入：\n%s", out)
	}
	if strings.Contains(out, "[00:10]副歌") || strings.Contains(out, "[01:20]副歌") || strings.Contains(out, "[00:30]主歌") {
		t.Fatalf("插入的译文行不应残留时间戳：\n%s", out)
	}
	if got, n := MergeTranslationCount("[00:01]a", "no timestamp"); n != 0 || got != "[00:01]a" {
		t.Fatalf("无法对位的译文不应计入 Trans：n=%d %q", n, got)
	}
	// 同一时间戳原文占两行时，译文应插在第一行之后，而不是最后一行之后。
	dupOut, dupN := MergeTranslationCount("[00:05]第一行\n[00:05]第二行", "[00:05]译文")
	if dupN != 1 || !strings.Contains(dupOut, "[00:05]第一行\n译文\n[00:05]第二行") {
		t.Fatalf("同时间戳应插到第一行后：n=%d\n%s", dupN, dupOut)
	}
}

func TestParseNeteaseSongsRejectsBusinessCode(t *testing.T) {
	body := []byte(`{"code":-460,"msg":"Cheating","result":{}}`)
	songs, code, err := parseNeteaseSongsCode(body)
	if err == nil || code != -460 || len(songs) != 0 {
		t.Fatalf("业务错误码必须报错而不是空结果：songs=%v code=%d err=%v", songs, code, err)
	}
}

func TestPickMBArtistPrefersExactOverAlias(t *testing.T) {
	artists := []MBArtistHit{
		{Name: "Other Name", Country: "US", Aliases: []struct {
			Name string `json:"name"`
		}{{Name: "周杰伦"}}, Score: 100},
		{Name: "周杰伦", Score: 95},
	}
	got := pickMBArtist(artists, artistkey.Key("周杰伦"))
	if got.Country != "" {
		t.Fatalf("主名精确命中应压过带国家码的别名命中：%+v", got)
	}
	// 主名精确有国家码时必须返回主名结果。
	artists[1].Country = "TW"
	got = pickMBArtist(artists, artistkey.Key("周杰伦"))
	if got.Country != "TW" {
		t.Fatalf("应返回主名精确命中的国家码，实际 %+v", got)
	}
}

func TestMergeTranslation(t *testing.T) {
	lyric := "[00:01.00]Hello\n[00:03.00]World"
	trans := "[00:01.00]你好\n[00:03.00]世界"
	out := MergeTranslation(lyric, trans)
	if !strings.Contains(out, "Hello") || !strings.Contains(out, "你好") ||
		!strings.Contains(out, "World") || !strings.Contains(out, "世界") {
		t.Fatalf("合并结果缺少原文或译文：%q", out)
	}
	if got := MergeTranslation(lyric, ""); got != lyric {
		t.Fatalf("无译文应原样返回：%q", got)
	}
	if got := MergeTranslation(lyric, "no timestamp"); got != lyric {
		t.Fatalf("无时间戳译文不应改动：%q", got)
	}
}

func TestQqLoginUinFromCookie(t *testing.T) {
	cases := map[string]string{
		"uin=o12345; other=1":   "12345",
		"a=1; p_uin=67890; b=2": "67890",
		"p_uin=o%31%32%33":      "123",
		"":                      "0",
		"a=1; b=2":              "0",
		"uin=not-a-number":      "0",
	}
	for ck, want := range cases {
		if got := QqLoginUinFromCookie(ck); got != want {
			t.Errorf("QqLoginUinFromCookie(%q)=%q，应为 %q", ck, got, want)
		}
	}
}

func TestQqMusicKeyCreatedAt(t *testing.T) {
	if got := QqMusicKeyCreatedAt("a=1; psrf_musickey_createtime=1700000000; b=2"); got != 1700000000 {
		t.Fatalf("创建时间=%d", got)
	}
	if got := QqMusicKeyCreatedAt("a=1"); got != 0 {
		t.Fatalf("缺少字段应返回 0：%d", got)
	}
	if got := QqMusicKeyCreatedAt("psrf_musickey_createtime=abc"); got != 0 {
		t.Fatalf("非法数字应返回 0：%d", got)
	}
}

func TestDecodeMaybeBase64(t *testing.T) {
	enc := base64.StdEncoding.EncodeToString([]byte("hello"))
	if got := DecodeMaybeBase64(enc); got != "hello" {
		t.Fatalf("base64 解码=%q", got)
	}
	if got := DecodeMaybeBase64("[00:01]原样"); got != "[00:01]原样" {
		t.Fatalf("以 [ 开头应原样返回：%q", got)
	}
	if got := DecodeMaybeBase64("not base64!!"); got != "not base64!!" {
		t.Fatalf("非 base64 应原样返回：%q", got)
	}
	if got := DecodeMaybeBase64(""); got != "" {
		t.Fatalf("空串=%q", got)
	}
	if got := DecodeMaybeBase64("Love"); got != "Love" {
		t.Fatalf("形似 base64 的纯文本应原样返回：%q", got)
	}
	if got := DecodeMaybeBase64(base64.StdEncoding.EncodeToString([]byte("[00:01]中文歌词"))); got != "[00:01]中文歌词" {
		t.Fatalf("有效 base64 歌词应正常解码：%q", got)
	}
	// 长串 base64 解出二进制/乱码时不能把密文原样当歌词。
	bin := base64.StdEncoding.EncodeToString([]byte{0x00, 0x01, 0xff, 0xfe, 0x51, 0x52, 0x43, 0x00})
	if got := DecodeMaybeBase64(bin); got != "" {
		t.Fatalf("base64 二进制载荷应丢弃：%q", got)
	}
	// 形态像 base64 但无法解码的长串同样丢弃。
	bad := strings.Repeat("A", 23) + "="
	if got := DecodeMaybeBase64(bad); got != "" {
		t.Fatalf("无法解码的 base64 形态长串应丢弃：%q", got)
	}
	// 正常无时间轴纯文本歌词/译文仍原样保留。
	plain := "This is a plain lyric line without timestamps"
	if got := DecodeMaybeBase64(plain); got != plain {
		t.Fatalf("普通纯文本应原样返回：%q", got)
	}
	// 长度刚好是 4 的倍数、只含字母的英文/罗马音歌词不能当成 base64 丢弃。
	for _, pure := range []string{"Thisisplainlyric", "AbCdEfGhIjKlMnOp"} {
		if got := DecodeMaybeBase64(pure); got != pure {
			t.Fatalf("纯字母歌词应原样返回：%q -> %q", pure, got)
		}
	}
}

func TestSortCandidates(t *testing.T) {
	list := []Candidate{{Score: 1}, {Score: 3}, {Score: 2}}
	SortCandidates(list)
	if list[0].Score != 3 || list[1].Score != 2 || list[2].Score != 1 {
		t.Fatalf("排序结果=%v", list)
	}
}

// 判定实现在 core，这里只做一次跨包回归（provider 取封面时依赖它）。
func TestLooksLikeImage(t *testing.T) {
	if !core.LooksLikeImage([]byte{0xff, 0xd8, 0xff, 0xe0}) {
		t.Fatal("JPEG 头应识别为图片")
	}
	if !core.LooksLikeImage([]byte("\x89PNG\r\n\x1a\n\x00")) {
		t.Fatal("PNG 头应识别为图片")
	}
	if core.LooksLikeImage([]byte("hello")) {
		t.Fatal("普通文本不应识别为图片")
	}
}

func TestNeteaseURLsAndHeaders(t *testing.T) {
	urls := NeteaseURLs("/api/test")
	if len(urls) != 3 {
		t.Fatalf("网易云候选 host 数=%d", len(urls))
	}
	for _, u := range urls {
		if !strings.HasSuffix(u, "/api/test") {
			t.Fatalf("URL=%q", u)
		}
	}
	if got := NeteaseHeaders()["Referer"]; got != "https://music.163.com/" {
		t.Fatalf("Referer=%q", got)
	}
	if got := QqHeaders()["Referer"]; got != "https://y.qq.com/" {
		t.Fatalf("QQ Referer=%q", got)
	}
}

func TestLrclibUA(t *testing.T) {
	if got := LrclibUA(runtimeFromObj(map[string]any{})); got != "MusicLibDoc/2.0" {
		t.Fatalf("默认 UA=%q", got)
	}
	cfg := runtimeFromObj(map[string]any{"lrclib": map[string]any{"contact": "a@b.com"}})
	if got := LrclibUA(cfg); !strings.Contains(got, "a@b.com") {
		t.Fatalf("带联系方式 UA=%q", got)
	}
}
