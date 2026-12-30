package provider

// 权重与「主专辑平台」也都是注册表数据：以前它们分别写在 core 的打分表和
// match 的缺省分支里，加平台就得回那两个包改代码。这里钉住「provider 注册
// 之后 core 真能查到」这条链路，否则注册等于没生效。

import (
	"reflect"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/providerkeys"
)

func TestProviderKeysCatalogMatchesSources(t *testing.T) {
	var names, cookies, optIn []string
	for _, s := range sources {
		names = append(names, s.Name)
		if s.CookieKey != "" {
			cookies = append(cookies, s.CookieKey)
		}
		if s.OptIn {
			optIn = append(optIn, s.Name)
		}
	}
	if !reflect.DeepEqual(names, providerkeys.Names()) {
		t.Fatalf("providerkeys.Names() = %v，与注册表 %v 不一致", providerkeys.Names(), names)
	}
	if !reflect.DeepEqual(cookies, providerkeys.CookieKeys()) {
		t.Fatalf("providerkeys.CookieKeys() = %v，与注册表 %v 不一致", providerkeys.CookieKeys(), cookies)
	}
	if !reflect.DeepEqual(optIn, providerkeys.OptInKeys()) {
		t.Fatalf("providerkeys.OptInKeys() = %v，与注册表 %v 不一致", providerkeys.OptInKeys(), optIn)
	}
}

func TestSourcePriorityReachesCore(t *testing.T) {
	want := map[string]float64{LabelLRCLIB: 6, LabelNetease: 2, LabelQQ: 1}
	for label, w := range want {
		src := SourceByLabel(label)
		if src == nil {
			t.Fatalf("注册表缺平台 %s", label)
		}
		if src.Priority != w {
			t.Fatalf("%s 的 Priority 是 %v，想要 %v", label, src.Priority, w)
		}
		if got := core.SourcePriority(label); got != w {
			t.Fatalf("core 没收到 %s 的权重：%v，想要 %v", label, got, w)
		}
	}
}

// 专辑记录缺 source 时要回落到主专辑平台，这个回落值不能再写死在 match 里。
func TestPrimaryAlbumLabel(t *testing.T) {
	if got := PrimaryAlbumLabel(); got != LabelNetease {
		t.Fatalf("主专辑平台是 %q，想要 %q", got, LabelNetease)
	}
	if n := len(Names()); n != 5 {
		t.Fatalf("Names() 返回 %d 个平台，想要 5 个", n)
	}
	if keys := CookieKeys(); len(keys) != 2 || keys[0] != "netease" || keys[1] != "qq" {
		t.Fatalf("CookieKeys() = %v，想要 [netease qq]（LRCLIB 无 Cookie）", keys)
	}
}

// 封面归一：别名要认，没有封面能力的平台（LRCLIB）要返回空，认不出的也不能猜。
func TestCoverKindUsesRegistry(t *testing.T) {
	cases := map[string]string{
		"netease": "netease", "网易云": "netease", "网易云音乐": "netease",
		"qq": "qq", "QQ音乐": "qq", "qqmusic": "qq",
		"lrclib": "", "LRCLIB": "", "不存在的平台": "", "": "",
	}
	for in, want := range cases {
		if got := coverKind(in); got != want {
			t.Fatalf("coverKind(%q) = %q，想要 %q", in, got, want)
		}
	}
}
