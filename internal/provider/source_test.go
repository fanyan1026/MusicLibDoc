package provider

// 注册表的形状就是对外契约：顺序决定检索优先级，展示名决定候选去重与按源取正文。
// 这几条一旦被动过，行为就变了，所以用测试钉住。

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

func TestSourcesRegistryShape(t *testing.T) {
	// 顺序即检索顺序：国内优先，境外兜底。新增平台要插队时必须同步改这里。
	want := []struct{ name, label string }{
		{"netease", LabelNetease},
		{"qq", LabelQQ},
		{"kuwo", LabelKuwo},
		{"kugou", LabelKugou},
		{"lrclib", LabelLRCLIB},
	}
	if len(sources) != len(want) {
		t.Fatalf("注册表有 %d 个平台，想要 %d 个", len(sources), len(want))
	}
	for i, src := range sources {
		if src.Name != want[i].name || src.Label != want[i].label {
			t.Fatalf("第 %d 个平台是 %s/%s，想要 %s/%s",
				i, src.Name, src.Label, want[i].name, want[i].label)
		}
		if src.Search == nil {
			t.Fatalf("%s 没有检索实现", src.Name)
		}
		if src.On == nil {
			t.Fatalf("%s 没有开关判断", src.Name)
		}
		// 展示名必须能反查回来，否则按源取正文会静默失效
		if sourceByLabel(src.Label) != src {
			t.Fatalf("sourceByLabel(%q) 没有回到 %s", src.Label, src.Name)
		}
		if sourceByName(src.Name) != src {
			t.Fatalf("sourceByName(%q) 没有回到 %s", src.Name, src.Label)
		}
	}
}

// 没有体检能力的平台要明确返回 false，而不是返回一个「看起来正常」的零值结果。
func TestCookieHealthForReportsMissingCapability(t *testing.T) {
	if _, ok := CookieHealthFor(runtimeFromObj(map[string]any{}), "lrclib", ""); ok {
		t.Fatal("LRCLIB 不该有 Cookie 体检能力")
	}
	if _, ok := CookieHealthFor(runtimeFromObj(map[string]any{}), "不存在的平台", "x"); ok {
		t.Fatal("未知平台不该有 Cookie 体检能力")
	}
	if h, ok := CookieHealthFor(runtimeFromObj(map[string]any{}), "netease", "  "); !ok || h.State != "unset" {
		t.Fatalf("网易云体检应返回 unset，实际 ok=%v state=%q", ok, h.State)
	}
	if h, ok := CookieHealthFor(runtimeFromObj(map[string]any{}), "qq", ""); !ok || h.State != "unset" {
		t.Fatalf("QQ 体检应返回 unset，实际 ok=%v state=%q", ok, h.State)
	}
}

// 专辑级能力也走注册表：两个平台都必须有检索与详情，其中只有 QQ 有「按歌手取
// 专辑列表」的专用接口（网易云没有），所以 ArtistAlbums 的空与非空同样要钉住，
// 否则新增平台时容易漏挂一项，让某平台的专辑核对静默退化。
func TestAlbumCapabilitiesOnRegistry(t *testing.T) {
	for _, name := range []string{"netease", "qq"} {
		src := sourceByName(name)
		if src == nil {
			t.Fatalf("注册表里找不到平台 %s", name)
		}
		if src.AlbumSearch == nil || src.AlbumDetail == nil {
			t.Fatalf("%s 缺少专辑检索或详情能力", name)
		}
	}
	if src := sourceByName("netease"); src.ArtistAlbums != nil {
		t.Fatal("网易云没有按歌手取专辑列表的接口，ArtistAlbums 必须留空")
	}
	if src := sourceByName("qq"); src.ArtistAlbums == nil {
		t.Fatal("QQ 的歌手专辑列表是专辑核对的主入口之一，不能留空")
	}
	if src := sourceByName("lrclib"); src != nil && (src.AlbumSearch != nil || src.AlbumDetail != nil) {
		t.Fatal("LRCLIB 只有歌词接口，不该挂专辑能力")
	}
}

// 上层要按 name / 展示名 / 别名三种写法里任意一种找到平台（前端传 name，候选里存
// 展示名，旧配置和用户输入可能是别名），所以反查必须全都能命中且大小写不敏感。
func TestSourceByAnyMatchesNameLabelAlias(t *testing.T) {
	cases := map[string]string{
		"netease": "netease", "网易云": "netease", "网易云音乐": "netease", "NETEASE": "netease",
		"qq": "qq", "QQ音乐": "qq", "qqmusic": "qq", "  QQ  ": "qq",
		"lrclib": "lrclib", "LRCLIB": "lrclib", "lrclib.net": "lrclib",
	}
	for in, want := range cases {
		src := SourceByAny(in)
		if src == nil || src.Name != want {
			t.Fatalf("SourceByAny(%q) = %v，想要 %s", in, src, want)
		}
	}
	if SourceByAny("  ") != nil || SourceByAny("不存在的平台") != nil {
		t.Fatal("空串或未知平台必须返回 nil")
	}
}

// ListSources 是前端的唯一数据源：新增平台后页面要自动多出一行，所以这里既钉
// 注册表条数，也钉「能力标志」与「Cookie 键」的口径 —— 一旦谁把能力写成按名字
// 判断，这个用例会先炸。
func TestListSourcesShape(t *testing.T) {
	got := ListSources(runtimeFromObj(map[string]any{}))
	if len(got) != 5 {
		t.Fatalf("ListSources 返回 %d 条，想要 5 条", len(got))
	}
	byName := map[string]map[string]any{}
	for _, s := range got {
		byName[core.Str(s["name"])] = s
	}
	netease := byName["netease"]
	qq := byName["qq"]
	lrclib := byName["lrclib"]
	if netease == nil || qq == nil || lrclib == nil {
		t.Fatalf("缺少平台条目：%v", byName)
	}
	if core.Str(netease["label"]) != LabelNetease || core.Str(qq["label"]) != LabelQQ {
		t.Fatal("展示名必须原样沿用 Label 常量")
	}
	// LRCLIB 没有 Cookie：cookie_key 空、health 能力 false，且需要联系邮箱
	if core.Str(lrclib["cookie_key"]) != "" {
		t.Fatal("LRCLIB 不该有 Cookie 键")
	}
	caps := func(o map[string]any) map[string]any {
		c, _ := o["caps"].(map[string]any)
		return c
	}
	if caps(lrclib)[capKeyHealth] != false || caps(lrclib)[capKeyNeedsContact] != true {
		t.Fatalf("LRCLIB 能力标志不对：%v", caps(lrclib))
	}
	if caps(netease)[capKeyHealth] != true || core.Str(netease["cookie_key"]) != "netease" {
		t.Fatal("网易云必须有 Cookie 体检能力")
	}
	if caps(netease)[capKeyArtistAlbums] != false || caps(qq)[capKeyArtistAlbums] != true {
		t.Fatal("歌手专辑列表能力：网易云 false、QQ true")
	}
	if caps(netease)[capKeyAlbum] != true || caps(qq)[capKeyAlbum] != true {
		t.Fatal("两个平台都必须有专辑检索/详情能力")
	}
}
