package seed

import (
	"strings"
	"testing"
	"unicode"

	"github.com/fanyan1026/MusicLibDoc/internal/naming"
)

// seedDupKey 把大小写、空格和常见标点抹平，只用于发现「同一艺人同一国家码」
// 的重复行；不参与运行时的艺人归并。
func seedDupKey(name string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(name)) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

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
	if e := cache[naming.NormArtistKey("坂井泉水")]; e.Code != "JP" || e.Source != "local" {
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

func TestSeedTSVNoDuplicateArtistRows(t *testing.T) {
	// 清单扩充时容易直接追加：同一个「主名|国家码」出现两行，后一行别名会被
	// 先到先得吞掉。去重后这里应保持零重复。
	for _, f := range []string{"seed_zh.tsv", "seed_jpkr.tsv", "seed_west.tsv"} {
		b, err := seedArtistFS.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		seen := map[string]int{}
		for i, line := range strings.Split(string(b), "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			parts := strings.Split(line, "|")
			if len(parts) < 2 {
				continue
			}
			key := seedDupKey(parts[0]) + "|" + strings.ToUpper(strings.TrimSpace(parts[1]))
			if first, ok := seen[key]; ok {
				t.Fatalf("%s 第 %d 行与第 %d 行重复：%s", f, i+1, first, key)
			}
			seen[key] = i + 1
		}
	}
}

// 清单整表重写时的覆盖守护：这些写法以前能命中，清理重复行后必须继续命中。
// 尤其是繁体主名 + 简体别名的组合：normArtistKey 不做繁转简，只留一半会漏。
func TestSeedAliasCoverageDoesNotRegress(t *testing.T) {
	cases := []struct{ name, code string }{
		{"太妍", "KR"},
		{"Edith Piaf", "FR"},
		{"請夏", "KR"},
		{"山口百恵", "JP"},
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

func seedLookup(name string) (RegionEntry, bool) {
	if name = strings.TrimSpace(name); name == "" {
		return RegionEntry{}, false
	}
	if e, ok := SeedArtists()[naming.NormArtistKey(name)]; ok {
		return e, true
	}
	if i := strings.IndexFunc(name, func(r rune) bool { return r == '(' || r == '（' }); i > 0 {
		if e, ok := SeedArtists()[naming.NormArtistKey(name[:i])]; ok {
			return e, true
		}
	}
	return RegionEntry{}, false
}
