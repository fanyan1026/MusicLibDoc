package provider

// 注册表的形状就是对外契约：顺序决定检索优先级，展示名决定候选去重与按源取正文。
// 这几条一旦被动过，行为就变了，所以用测试钉住。

import "testing"

func TestSourcesRegistryShape(t *testing.T) {
	// 顺序即检索顺序：国内优先，境外兜底。新增平台要插队时必须同步改这里。
	want := []struct{ name, label string }{
		{"netease", LabelNetease},
		{"qq", LabelQQ},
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
	if _, ok := CookieHealthFor(Obj{}, "lrclib", ""); ok {
		t.Fatal("LRCLIB 不该有 Cookie 体检能力")
	}
	if _, ok := CookieHealthFor(Obj{}, "不存在的平台", "x"); ok {
		t.Fatal("未知平台不该有 Cookie 体检能力")
	}
	if h, ok := CookieHealthFor(Obj{}, "netease", "  "); !ok || h.State != "unset" {
		t.Fatalf("网易云体检应返回 unset，实际 ok=%v state=%q", ok, h.State)
	}
	if h, ok := CookieHealthFor(Obj{}, "qq", ""); !ok || h.State != "unset" {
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
