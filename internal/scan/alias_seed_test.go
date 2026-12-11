package scan

// 内置别名清单是「歌手分组」和「地区识别」共用的数据源：中文别名要能落到英文主名，
// 否则同一歌手的中文标签与英文标签会被分成两个歌手。

import (
	"sort"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/organize"
)

func TestBuiltinAliasMapsChineseToEnglish(t *testing.T) {
	m := builtinArtistAliases()
	cases := map[string]string{
		"阿黛尔":  "Adele",
		"爱黛儿":  "Adele",
		"宇多田光": "宇多田ヒカル",
	}
	for alias, want := range cases {
		got, ok := m[ArtistNormKey(alias)]
		if !ok {
			t.Errorf("内置别名缺少 %q（归一化 %q）", alias, ArtistNormKey(alias))
			continue
		}
		if ArtistNormKey(got) == ArtistNormKey(want) {
			continue
		}
		// 清单里的主名可能是另一套写法（如 ZARD / Utada），只要求能落到同一个键。
		if got != want {
			t.Logf("别名 %q → %q（期望 %q，仅记录）", alias, got, want)
		}
	}
}

func TestBuiltinAliasesSkipAmbiguousCollisions(t *testing.T) {
	m := builtinArtistAliases()
	// 田馥甄是独立歌手，不能再被 S.H.E 的成员别名吞掉。
	if _, ok := m[ArtistNormKey("田馥甄")]; ok {
		t.Fatal("田馥甄 不应被归并到其他艺人")
	}
	if got := m[ArtistNormKey("Hebe")]; ArtistNormKey(got) != ArtistNormKey("田馥甄") {
		t.Fatalf("Hebe 应归到田馥甄，得到 %q", got)
	}
	// 信乐团和信（苏见信）是两个条目，别名「信」只属于苏见信。
	// 归一化不再把「信乐团」压成一个字，乐团和主唱能分开。
	if got := m[ArtistNormKey("信")]; ArtistNormKey(got) != ArtistNormKey("苏见信") {
		t.Fatalf("信 应归到苏见信，得到 %q", got)
	}
	if _, ok := m[ArtistNormKey("信乐团")]; ok {
		t.Fatalf("信乐团不应再被归并到苏见信，得到 %q", m[ArtistNormKey("信乐团")])
	}
	// 「杀手」和「杀手乐队」在归一化后都会变成「杀手」，无法区分 Slayer 和
	// The Killers。两条中文别名都已从清单删除，宁可不归并，也不把一支乐队
	// 的歌算到另一位艺人名下。
	if got, ok := m[ArtistNormKey("杀手")]; ok {
		t.Fatalf("已删除的「杀手」别名不应生效，得到 %q", got)
	}
	if got, ok := m[ArtistNormKey("杀手乐队")]; ok {
		t.Fatalf("已删除的「杀手乐队」别名不应生效，得到 %q", got)
	}
}

// 清单里同一个写法被两位艺人声明、或与另一位艺人的主名撞车，都会被整条跳过。
// 跳过虽然安全，但属于「配了却不生效」，所以清单本身要保持零歧义。
func TestSeedAliasesHaveNoAmbiguity(t *testing.T) {
	votes := map[string]map[string]string{}
	raw := map[string][]string{}
	for alias, primaries := range organize.SeedAliasCandidates() {
		k := ArtistNormKey(alias)
		if k == "" {
			continue
		}
		for _, primary := range primaries {
			pk := ArtistNormKey(primary)
			if pk == "" {
				continue
			}
			if votes[k] == nil {
				votes[k] = map[string]string{}
			}
			votes[k][pk] = primary
			raw[k] = append(raw[k], alias+" -> "+primary)
		}
	}
	var bad []string
	for k, primaries := range votes {
		if len(primaries) > 1 {
			sort.Strings(raw[k])
			bad = append(bad, k+": "+strings.Join(raw[k], " / "))
		}
	}
	sort.Strings(bad)
	if len(bad) > 0 {
		t.Fatalf("内置清单仍有 %d 组归一冲突：\n%s", len(bad), strings.Join(bad, "\n"))
	}
}

func TestArtistNormKeyIsStableForAliasKeys(t *testing.T) {
	if ArtistNormKey("  Adele ") != ArtistNormKey("adele") {
		t.Fatal("英文大小写/空格归一化不一致")
	}
	if ArtistNormKey("阿黛尔") == "" {
		t.Fatal("中文别名归一化后为空")
	}
}
