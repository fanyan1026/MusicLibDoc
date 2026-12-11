package organize

import "testing"

func TestSeedArtistsLookup(t *testing.T) {
	// 本地清单：中文名、英文名、别名都能命中同一个人。
	cases := []struct{ name, code string }{
		{"坂井泉水", "JP"},
		{"ZARD", "JP"},
		{"宇多田ヒカル", "JP"},
		{"周杰伦", "CN"},
		{"Jay Chou", "CN"},
		{"Adele", "GB"},
		{"Bebel Gilberto", "BR"},
		{"梁静茹", "MY"},
	}
	for _, c := range cases {
		e, ok := seedLookup(c.name)
		if !ok || e.Code != c.code {
			t.Fatalf("%s 命中 %q ok=%v，想要 %q", c.name, e.Code, ok, c.code)
		}
	}
	if _, ok := seedLookup("完全不存在的歌手名"); ok {
		t.Fatal("清单里没有的名字不该命中")
	}
}

func TestSeedArtistsFeedRegionCache(t *testing.T) {
	// 清单条目要进缓存：识别任务据此跳过已知道的歌手，整理时据此定类。
	cache := SeedArtists()
	if e := cache[normArtistKey("坂井泉水")]; e.Code != "JP" || e.Source != "local" {
		t.Fatalf("坂井泉水 = %#v，应当在本地清单里是 JP", e)
	}
}

func TestSeedAliasTable(t *testing.T) {
	// 别名表把拼音、英文名、中文译名、俗称都指到同一个主名。
	cases := []struct{ name, code string }{
		{"Zhou Jielun", "CN"},
		{"周董", "CN"},
		{"阿黛尔", "GB"},
		{"霉霉", "US"},
		{"Izumi Sakai", "JP"},
		{"米津玄师", "JP"},
		{"黄老板", "GB"},
		{"火星哥", "US"},
	}
	for _, c := range cases {
		e, ok := seedLookup(c.name)
		if !ok || e.Code != c.code {
			t.Fatalf("%s 命中 %q ok=%v，想要 %q", c.name, e.Code, ok, c.code)
		}
	}
}

func TestSeedScaleAndSamples(t *testing.T) {
	all := SeedArtists()
	if len(all) < 2000 {
		t.Fatalf("清单只有 %d 条别名索引，扩充后应远大于 2000", len(all))
	}
	cases := []struct{ name, code, kind string }{
		{"痛仰乐队", "CN", "Group"},
		{"草东没有派对", "TW", "Group"},
		{"Official髭男dism", "JP", "Group"},
		{"宇多田ヒカル", "JP", "female"},
		{"Doja Cat", "US", "female"},
		{"ABBA", "SE", "Group"},
		{"Fleet Foxes", "US", "Group"},
		{"万能青年旅店", "CN", "Group"},
		{"张学友", "HK", "male"},
		{"陈奕迅", "HK", "male"},
		{"S.H.E", "TW", "Group"},
		{"五月天", "TW", "Group"},
		{"霉霉", "US", "female"},
		{"黄老板", "GB", "male"},
		{"邓紫棋", "HK", "female"},
	}
	for _, c := range cases {
		e, ok := seedLookup(c.name)
		if !ok || e.Code != c.code {
			t.Fatalf("%s = %q ok=%v，想要 %q", c.name, e.Code, ok, c.code)
		}
		if c.kind == "Group" && e.Type != "Group" {
			t.Fatalf("%s 的 type = %q，想要 Group", c.name, e.Type)
		}
	}
}
