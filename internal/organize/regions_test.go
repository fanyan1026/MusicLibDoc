package organize

// 分类层与地区缓存的单元测试：全部纯函数，不需要联网，也不需要真实曲库。

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/media"
	"github.com/fanyan1026/MusicLibDoc/internal/seed"
)

func TestManualRegionsOverride(t *testing.T) {
	// 手工归类优先级最高：识别结果、字形都改不了它；类别名也按 dirs 换成库里目录名。
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "中文"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := map[string]any{"organize": map[string]any{
		"regions": map[string]any{
			"enabled": true,
			"dirs":    map[string]any{"华语": "中文"},
			"manual":  map[string]any{"周杰伦": "华语"},
		},
		"categories": []interface{}{map[string]any{"dir": "华语", "script": "han"}},
	}}
	rc := regionsFromConfig(cfg)
	if got := rc.Manual[normArtistKey("周杰伦")]; got != "华语" {
		t.Fatalf("手工归类没读到：%q", got)
	}
	if got := regionsFromConfig(map[string]any{}).Manual[normArtistKey("周杰伦")]; got != "" {
		t.Fatalf("空配置不该有手工归类：%q", got)
	}
	r := &Rule{Template: "{分类}/{歌名}", Root: root,
		Categories: rc.Categories}
	EnrichRuleRegions(rc, r)
	if got := r.ArtistRegions[normArtistKey("周杰伦")]; got != "中文" {
		t.Fatalf("手工归类应换成库里目录名「中文」，得到 %q", got)
	}
}

func TestCategoryForCountry(t *testing.T) {
	m := map[string]string{"CN": "华语", "JP": "日韩"}
	cases := []struct{ code, want string }{
		{"JP", "日韩"},
		{"jp", "日韩"},   // 小写也要认
		{" CN ", "华语"}, // 空格要吃掉
		{"GB", "欧美"},   // 没映射 → 兜底
		{"", "欧美"},     // 识别不出国家码 → 也进兜底类（「其它」）
	}
	for _, c := range cases {
		if got := CategoryForCountry(c.code, m, "欧美"); got != c.want {
			t.Errorf("CategoryForCountry(%q)=%q，期望 %q", c.code, got, c.want)
		}
	}
	if got := CategoryForCountry("GB", m, ""); got != "" {
		t.Errorf("兜底为空时不该出分类，得到 %q", got)
	}
}

func TestRegionLayerSwitchOff(t *testing.T) {
	// 关掉地区层以后，规则整体不参与：{分类}/ 这一层取不到值，路径少一层。
	off := map[string]any{"organize": map[string]any{
		"regions":    map[string]any{"enabled": false},
		"categories": []interface{}{map[string]any{"dir": "华语", "script": "han"}},
	}}
	rcOff := regionsFromConfig(off)
	if rcOff.Enabled {
		t.Fatal("enabled=false 应该判定为关")
	}
	if got := rcOff.Categories; got != nil {
		t.Fatalf("关掉后不该再返回分类规则：%#v", got)
	}
	rcOn := regionsFromConfig(map[string]any{"organize": map[string]any{
		"enabled":    true,
		"categories": []interface{}{map[string]any{"dir": "华语", "script": "han"}},
	}})
	r := &Rule{Template: "{分类}/{歌名}", Root: t.TempDir(),
		Categories: rcOn.Categories}
	// 写着华语一类，另外三类（日韩/欧美/其它）由程序内置兜底补上，共四条。
	if len(r.Categories) != 4 {
		t.Fatalf("开着时规则应该还在：%#v", r.Categories)
	}
	EnrichRuleRegions(rcOff, r)
	if len(r.Categories) != 0 {
		t.Fatalf("跑完补全后规则应被清空：%#v", r.Categories)
	}
	if !regionsFromConfig(map[string]any{}).Enabled {
		t.Fatal("没写 enabled 时默认按开处理")
	}
}

func TestCategoryDirsRenameStandardNames(t *testing.T) {
	// 库里华语那层叫「国语」、欧美那层叫「西乐」：设置里固定下来以后，
	// 规则和国家码映射里的标准名都要换过去，不能再去新建「华语」目录。
	cfg := map[string]any{"organize": map[string]any{"regions": map[string]any{
		"dirs": map[string]any{"华语": "国语", "欧美": "西乐", "其它": "", "日韩": "日韩"},
	}}}
	dirs := regionsFromConfig(cfg).Dirs
	if dirs["华语"] != "国语" || dirs["欧美"] != "西乐" {
		t.Fatalf("读到固定目录名不对：%#v", dirs)
	}
	if _, ok := dirs["其它"]; ok {
		t.Fatalf("空值不该进映射：%#v", dirs)
	}

	cats := []CategoryRule{{Dir: "华语", Script: "han"}, {Dir: "日韩", Script: "kana"}, {Dir: "欧美"}}
	RenameCategoryDirs(cats, dirs)
	if cats[0].Dir != "国语" || cats[1].Dir != "日韩" || cats[2].Dir != "西乐" {
		t.Fatalf("规则换名不对：%#v", cats)
	}

	m := map[string]string{"CN": "华语", "JP": "日韩", "GB": "欧美"}
	m, def := RenameRegionMap(m, "华语", dirs)
	if m["CN"] != "国语" || m["JP"] != "日韩" || m["GB"] != "西乐" || def != "国语" {
		t.Fatalf("国家码映射换名不对：%#v def=%q", m, def)
	}

	// 没配固定名时原样返回，不能把已有行为改掉。
	if got := regionsFromConfig(map[string]any{}).Dirs; got != nil {
		t.Fatalf("空配置不该产出映射：%#v", got)
	}
}

func TestMergeCachedRegionsKeepsLibraryFirst(t *testing.T) {
	// 库里已经有「飞儿乐团 → 中文歌手」，缓存里说什么都不该覆盖。
	regions := map[string]string{normArtistKey("飞儿乐团"): "中文歌手"}
	cache := map[string]seed.RegionEntry{
		normArtistKey("飞儿乐团"):  {Code: "TW"},
		normArtistKey("Adele"): {Code: "GB"},
		normArtistKey("查不到"):   {Code: ""},
	}
	MergeCachedRegions(regions, cache, map[string]string{"TW": "华语"}, "欧美", RegionSplit{}, nil)
	if regions[normArtistKey("飞儿乐团")] != "中文歌手" {
		t.Errorf("库内目录被缓存覆盖了：%q", regions[normArtistKey("飞儿乐团")])
	}
	if regions[normArtistKey("Adele")] != "欧美" {
		t.Errorf("缓存里的 Adele 没补进来：%q", regions[normArtistKey("Adele")])
	}
	// 识别不出国家码（空码）的，直接落兜底类「其它」，不再悬空。
	if regions[normArtistKey("查不到")] != "欧美" {
		t.Errorf("空国家码应落兜底类，得到 %q", regions[normArtistKey("查不到")])
	}
}

func TestArtistRegionBeatsScript(t *testing.T) {
	// 「坂井泉水」全是汉字，字形法会判中文；但已知她在日韩，就必须听已知的。
	r := Rule{
		Categories: []CategoryRule{
			{Dir: "中文歌手", Script: "han"},
			{Dir: "日韩", Script: "kana"},
		},
		ArtistRegions: map[string]string{normArtistKey("坂井泉水"): "日韩"},
	}
	got, ok := pickCategoryFor(r, ai("x.flac", "t", "坂井泉水", "a", ""), "坂井泉水")
	if !ok || got != "日韩" {
		t.Errorf("已知映射应优先于字形，得到 %q/%v", got, ok)
	}
}

func TestScanArtistRegions(t *testing.T) {
	root := t.TempDir()
	dirs := func(parts ...string) string { return filepath.Join(root, filepath.Join(parts...)) }
	rules := []CategoryRule{{Dir: "华语"}, {Dir: "日韩"}, {Dir: "欧美"}}
	m := scanArtistRegionsFrom(root, rules, []string{
		dirs("华语", "周杰伦", "2005 - 十一月的萧邦"),
		dirs("华语", "女歌手", "蔡依林", "2003 - 看我72变"), // 多层分类：不能把「女歌手」当艺人
		dirs("日韩", "组合", "BTS", "2016 - Wings"),
		dirs("欧美", "Adele", "2011 - 21"),
		dirs("华语", "周杰伦 单曲集"),          // 歌直接放在艺人目录里，没有专辑层
		dirs("未分类", "某歌手", "2000 - X"), // 不在分类规则里
		dirs("日韩", "2016 - 合集", "专辑"),  // 艺人层带年份：不当艺人
	})
	if m[normArtistKey("周杰伦")] != "华语" {
		t.Errorf("周杰伦应映射到华语：%v", m)
	}
	if m[normArtistKey("蔡依林")] != "华语" {
		t.Errorf("三层结构下蔡依林应映射到华语：%v", m)
	}
	if _, ok := m[normArtistKey("女歌手")]; ok {
		t.Error("中间分类层「女歌手」不该被当成艺人")
	}
	if m[normArtistKey("BTS")] != "日韩" {
		t.Errorf("BTS 应映射到日韩：%v", m)
	}
	if m[normArtistKey("Adele")] != "欧美" {
		t.Errorf("Adele 应映射到欧美：%v", m)
	}
	if m[normArtistKey("周杰伦 单曲集")] != "华语" {
		t.Errorf("艺人目录直接放歌时应认出该艺人：%v", m)
	}
	if _, ok := m[normArtistKey("某歌手")]; ok {
		t.Error("不在分类规则里的目录不该被当成分类")
	}
	if _, ok := m[normArtistKey("2016 - 合集")]; ok {
		t.Error("带年份的目录应被跳过")
	}
}

func TestDetectScript(t *testing.T) {
	cases := []struct{ name, want string }{
		{"周杰伦", "han"},
		{"宇多田ヒカル", "kana"},
		{"BTS", "latin"},
		{"방탄소년단", "hangul"},
		{"周杰伦 BTS", "han"},     // 混排里有汉字 → han
		{"미연 & 周杰伦", "hangul"}, // 韩文优先
	}
	for _, c := range cases {
		if got := detectScript(c.name); got != c.want {
			t.Errorf("detectScript(%q)=%q，期望 %q", c.name, got, c.want)
		}
	}
}

func TestAlignRegionMapUsesLibraryNames(t *testing.T) {
	root := t.TempDir()
	for _, d := range []string{"中文歌手", "日韩", "欧美"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// 默认映射写的是标准名「华语」，库里的目录叫「中文歌手」。
	m, def := AlignRegionMap(root, map[string]string{"CN": "华语", "TW": "华语", "JP": "日韩"}, "")
	if m["CN"] != "中文歌手" || m["TW"] != "中文歌手" {
		t.Errorf("华语没对齐到库里的中文歌手：%v", m)
	}
	if m["JP"] != "日韩" {
		t.Errorf("日韩本身就在库里，不该动：%v", m)
	}
	if def != "欧美" {
		t.Errorf("没配兜底时应自动用库里的欧美目录兜底，得到 %q", def)
	}
}

func TestAlignRegionMapKeepsUnknownCategory(t *testing.T) {
	root := t.TempDir()
	// 库里只有华语一类：不能把「日韩」当成华语，也不能硬造一个兜底。
	if err := os.MkdirAll(filepath.Join(root, "华语"), 0o755); err != nil {
		t.Fatal(err)
	}
	m, def := AlignRegionMap(root, map[string]string{"CN": "华语", "JP": "日韩"}, "欧美")
	if m["JP"] != "日韩" {
		t.Errorf("库里没有的类别应原样保留，得到 %v", m)
	}
	if def != "欧美" {
		t.Errorf("库里没有欧美目录时不该改成别的，得到 %q", def)
	}
}

func TestAlignRegionMapNoDirs(t *testing.T) {
	// 空库（还没建分类目录）：原样返回，不猜。
	m, def := AlignRegionMap(t.TempDir(), map[string]string{"CN": "华语"}, "")
	if m["CN"] != "华语" || def != "" {
		t.Errorf("空库不该改动映射，得到 %v / %q", m, def)
	}
}

func TestSubDirForEntry(t *testing.T) {
	sp := RegionSplit{Male: "男歌手", Female: "女歌手", Group: "组合"}
	cases := []struct {
		e    seed.RegionEntry
		want string
	}{
		{seed.RegionEntry{Gender: "male", Type: "Person"}, "男歌手"},
		{seed.RegionEntry{Gender: "female", Type: "Person"}, "女歌手"},
		{seed.RegionEntry{Gender: "", Type: "Group"}, "组合"},
		{seed.RegionEntry{Gender: "male", Type: "Group"}, "组合"}, // 组合优先于性别
		{seed.RegionEntry{Gender: "non-binary", Type: "Person"}, ""},
		{seed.RegionEntry{Gender: "", Type: ""}, ""},
	}
	for _, c := range cases {
		if got := SubDirForEntry(c.e, sp); got != c.want {
			t.Fatalf("SubDirForEntry(%+v) = %q，想要 %q", c.e, got, c.want)
		}
	}
}

func TestRegionSplitFromConfigDefaults(t *testing.T) {
	// 默认 auto：跟着库里结构走，既不是无条件细分，也不是无条件关闭。
	rc := regionsFromConfig(map[string]any{})
	if rc.SplitMode != SplitAuto {
		t.Fatalf("默认 mode = %q，想要 auto", rc.SplitMode)
	}
	if rc.Split.Male != "男歌手" || rc.Split.Female != "女歌手" || rc.Split.Group != "组合" {
		t.Fatalf("默认目录名不对：%+v", rc.Split)
	}
	// 显式关掉
	cfg := map[string]any{"organize": map[string]any{"regions": map[string]any{"split": map[string]any{"mode": "off"}}}}
	if rc := regionsFromConfig(cfg); rc.SplitMode != SplitOff {
		t.Fatalf("mode=off 没生效：%q", rc.SplitMode)
	}
	// 老配置只有 enabled=false
	cfg2 := map[string]any{"organize": map[string]any{"regions": map[string]any{"split": map[string]any{"enabled": false}}}}
	if rc := regionsFromConfig(cfg2); rc.SplitMode != SplitOff {
		t.Fatalf("enabled=false 应当等价于 off：%q", rc.SplitMode)
	}
	// 显式强制开
	cfg3 := map[string]any{"organize": map[string]any{"regions": map[string]any{"split": map[string]any{"mode": "on"}}}}
	if rc := regionsFromConfig(cfg3); rc.SplitMode != SplitOn {
		t.Fatalf("mode=on 没生效：%q", rc.SplitMode)
	}
}

func TestDetectSplitShapeAndDecide(t *testing.T) {
	root := filepath.Join(t.TempDir(), "music")
	rules := []CategoryRule{{Dir: "华语"}, {Dir: "日韩"}}
	flat := []string{
		filepath.Join(root, "华语", "周杰伦", "2005 - 十一月的萧邦"),
		filepath.Join(root, "华语", "陈奕迅", "2003 - 黑·白·灰"),
	}
	deep := []string{
		filepath.Join(root, "日韩", "女歌手", "宇多田ヒカル", "1999 - First Love"),
		filepath.Join(root, "日韩", "组合", "BTS", "2016 - WINGS"),
	}
	shape := DetectSplitShape(root, rules, append(append([]string{}, flat...), deep...))
	if shape["华语"].Flat != 2 || shape["华语"].Deep != 0 {
		t.Fatalf("华语 shape = %+v，想要 2 平 0 深", shape["华语"])
	}
	if shape["日韩"].Deep != 2 || shape["日韩"].Flat != 0 {
		t.Fatalf("日韩 shape = %+v，想要 0 平 2 深", shape["日韩"])
	}

	sp := RegionSplit{Male: "男歌手", Female: "女歌手", Group: "组合"}
	// auto：平三层的华语不细分，已细分的日韩细分
	if SplitWanted(SplitAuto, sp, "华语", shape) {
		t.Fatal("auto 下平三层库不该给华语加细分层")
	}
	if !SplitWanted(SplitAuto, sp, "日韩", shape) {
		t.Fatal("auto 下已经细分的日韩应当继续细分")
	}
	// 强制开 / 关
	if !SplitWanted(SplitOn, sp, "华语", shape) {
		t.Fatal("mode=on 时应当强制细分")
	}
	if SplitWanted(SplitOff, sp, "日韩", shape) {
		t.Fatal("mode=off 时不该细分")
	}
	// 全新库：没有任何专辑，auto 保持平
	if SplitWanted(SplitAuto, sp, "欧美", nil) {
		t.Fatal("没有库结构数据时 auto 应当保持平")
	}
}

func TestMergeCachedRegionsSplitsByGender(t *testing.T) {
	cache := map[string]seed.RegionEntry{
		normArtistKey("蔡依林"): {Code: "TW", Gender: "female", Type: "Person"},
		normArtistKey("五月天"): {Code: "TW", Type: "Group"},
		normArtistKey("某人"):  {Code: "TW"},
	}
	regions := map[string]string{}
	MergeCachedRegions(regions, cache, map[string]string{"TW": "华语"}, "",
		RegionSplit{Male: "男歌手", Female: "女歌手", Group: "组合"}, func(string) bool { return true })
	if regions[normArtistKey("蔡依林")] != "华语/女歌手" {
		t.Fatalf("蔡依林 = %q", regions[normArtistKey("蔡依林")])
	}
	if regions[normArtistKey("五月天")] != "华语/组合" {
		t.Fatalf("五月天 = %q", regions[normArtistKey("五月天")])
	}
	if regions[normArtistKey("某人")] != "华语" {
		t.Fatalf("无性别 = %q，应当只到地区层", regions[normArtistKey("某人")])
	}
}

func TestMultiLanguageRegionUsesDisplayName(t *testing.T) {
	// 缓存键是归一化后的英文写法（ericmoo），但展示名还是中文。
	// 字形判断必须看展示名，否则巫启贤会被归到「其它」。
	cache := map[string]seed.RegionEntry{
		normArtistKey("Eric Moo"): {Name: "巫启贤", Code: "MY"},
	}
	regions := map[string]string{}
	m := map[string]string{"CN": "国语"}
	MergeCachedRegions(regions, cache, m, "其它", RegionSplit{}, nil)
	if got := regions[normArtistKey("Eric Moo")]; got != "国语" {
		t.Fatalf("巫启贤应按中文展示名进华语，得到 %q", got)
	}
}

func TestAppendBuiltinCategoryRulesWhenEmpty(t *testing.T) {
	// 用户把分类表清空后，仍要补回内置四类，否则新艺人没有兜底可落。
	rules := regionsFromConfig(map[string]any{"organize": map[string]any{
		"categories": []interface{}{},
	}}).Categories
	if len(rules) != 4 {
		t.Fatalf("空分类表应补回内置四类，得到 %#v", rules)
	}
	hasOther := false
	for _, r := range rules {
		if r.Dir == "其它" && r.Other {
			hasOther = true
		}
	}
	if !hasOther {
		t.Fatalf("内置规则应包含「其它」兜底：%#v", rules)
	}
}

func TestBuiltinRegionMatching(t *testing.T) {
	// 用户只写了一类（华语），欧美/其它由程序内置：日韩按假名、欧美按拉丁名、
	// 谁都对不上的落「其它」，不再摊在库根。
	cfg := map[string]any{"organize": map[string]any{
		"categories": []interface{}{map[string]any{"dir": "华语", "script": "han"}},
		"regions":    map[string]any{"dirs": map[string]any{"华语": "国语", "其它": "其他"}},
	}}
	r := Rule{Categories: regionsFromConfig(cfg).Categories}
	cases := []struct{ artist, want string }{
		{"周杰伦", "国语"},
		{"宇多田ヒカル", "日韩"},
		{"Adele", "欧美"},
		{"???", "其他"},
	}
	for _, c := range cases {
		if got, ok := pickCategoryFor(r, &media.AudioInfo{}, c.artist); !ok || got != c.want {
			t.Fatalf("%s 落地 %q ok=%v，想要 %q", c.artist, got, ok, c.want)
		}
	}
}

func TestBuiltinCountryGroups(t *testing.T) {
	// 中东 / 拉美 / 俄罗斯 / 澳洲内置算欧美：配置里只要用了欧美这一类，
	// 这些没写进 map 的码也能落欧美；用户没启用欧美时仍走兜底。
	m := map[string]string{"US": "欧美"}
	for _, code := range []string{"BR", "MX", "SA", "AE", "TR", "IL", "RU", "AU"} {
		if got := CategoryForCountry(code, m, "其它"); got != "欧美" {
			t.Fatalf("%s = %q，应当欧美", code, got)
		}
	}
	if got := CategoryForCountry("BR", map[string]string{"CN": "华语"}, "其它"); got != "其它" {
		t.Fatalf("没启用欧美时 BR = %q，应当兜底", got)
	}
	if got := CategoryForCountry("CN", m, "其它"); got != "其它" {
		t.Fatalf("CN 不在映射里 = %q，应当兜底", got)
	}
}

func TestMultiLanguageRegionByScript(t *testing.T) {
	// 新加坡/马来西亚不能按国家一刀切：中文名（梁静茹、林俊杰）进华语，
	// 当地英文名艺人按兜底走，不硬塞进欧美。
	m := map[string]string{"CN": "国语", "US": "欧美"}
	regions := map[string]string{}
	cache := map[string]seed.RegionEntry{
		normArtistKey("梁静茹"):             {Code: "MY"},
		normArtistKey("林俊杰"):             {Code: "SG"},
		normArtistKey("The Sam Willows"): {Code: "SG"},
	}
	MergeCachedRegions(regions, cache, m, "其它", RegionSplit{}, nil)
	if regions[normArtistKey("梁静茹")] != "国语" || regions[normArtistKey("林俊杰")] != "国语" {
		t.Fatalf("中文名应进华语：%#v", regions)
	}
	if regions[normArtistKey("The Sam Willows")] != "其它" {
		t.Fatalf("英文名应兜底：%#v", regions)
	}
}

func TestManualRegionAcceptsDirName(t *testing.T) {
	// 旧界面会把「库里文件夹名」写进 regions.manual；读取时要转回类别名，
	// 否则预览按类别找不到规则，落位会和页面显示不一致。
	cfg := map[string]any{"organize": map[string]any{
		"regions": map[string]any{"dirs": map[string]any{"华语": "1", "欧美": "2"}, "manual": map[string]any{"Adele": "2"}},
	}}
	if got := regionsFromConfig(cfg).Manual[normArtistKey("Adele")]; got != "欧美" {
		t.Fatalf("目录名 2 应转成类别「欧美」，得到 %q", got)
	}
	cfg2 := map[string]any{"organize": map[string]any{
		"regions": map[string]any{"dirs": map[string]any{"华语": "1", "欧美": "2"}, "manual": map[string]any{"Adele": "欧美"}},
	}}
	if got := regionsFromConfig(cfg2).Manual[normArtistKey("Adele")]; got != "欧美" {
		t.Fatalf("类别名不该被改坏，得到 %q", got)
	}
}

func TestRegionsFromConfigBundlesSettings(t *testing.T) {
	cfg := map[string]any{"organize": map[string]any{
		"regions": map[string]any{
			"enabled": true,
			"skip":    []interface{}{" 周杰伦 ", "", "Adele"},
			"dirs":    map[string]any{"华语": " 国语 ", "其它": ""},
			"map":     map[string]any{"cn": " 华语 ", "bad": "群星"},
			"default": "其它",
			"manual":  map[string]any{"Adele": "国语"},
			"split":   map[string]any{"mode": "on", "male": "男歌手"},
		},
		"categories": []interface{}{map[string]any{"dir": "华语", "script": "han"}},
	}}
	rc := regionsFromConfig(cfg)
	if !rc.Enabled || rc.SplitMode != SplitOn || rc.Split.Male != "男歌手" {
		t.Fatalf("开关/细分配置解析不对：%+v", rc)
	}
	if len(rc.Skip) != 2 || rc.Skip[0] != "周杰伦" || rc.Skip[1] != "Adele" {
		t.Fatalf("skip 应去掉空白与空项：%#v", rc.Skip)
	}
	if rc.Dirs["华语"] != "国语" || rc.Dirs["其它"] != "" {
		t.Fatalf("dirs 解析不对：%#v", rc.Dirs)
	}
	if rc.CountryMap["CN"] != "华语" || len(rc.CountryMap) != 1 {
		t.Fatalf("国家码映射解析不对：%#v", rc.CountryMap)
	}
	if rc.Manual[normArtistKey("Adele")] != "华语" {
		t.Fatalf("手工归类目录名应转回类别名：%#v", rc.Manual)
	}
	if len(rc.Categories) != 4 || rc.Categories[0].Dir != "国语" {
		t.Fatalf("分类规则应补齐内置并换名：%#v", rc.Categories)
	}
}

func TestConfigFromOrganizeSnapshot(t *testing.T) {
	empty := configFromMap(map[string]any{})
	if empty.Inbox != "" || empty.Root != "" || empty.Template != DefaultTemplate ||
		empty.Overwrite != "quality" || !empty.ReuseAlbumDir || !empty.Regions.Enabled {
		t.Fatalf("空配置默认值错误：%+v", empty)
	}

	cfg := configFromMap(map[string]any{"organize": map[string]any{
		"inbox": " /tmp/inbox ", "root": " /tmp/root ", "template": " {艺人}/{歌名} ",
		"overwrite": " SKIP ", "reuse_album_dir": false,
		"regions": map[string]any{"enabled": false, "default": "其它"},
	}})
	if cfg.Inbox != "/tmp/inbox" || cfg.Root != "/tmp/root" || cfg.Template != "{艺人}/{歌名}" ||
		cfg.Overwrite != "skip" || cfg.ReuseAlbumDir || cfg.Regions.Enabled || cfg.Regions.Default != "其它" {
		t.Fatalf("organize 配置解析错误：%+v", cfg)
	}
}
