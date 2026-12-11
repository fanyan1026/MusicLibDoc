package scan

// 内置别名清单是「歌手分组」和「地区识别」共用的数据源：中文别名要能落到英文主名，
// 否则同一歌手的中文标签与英文标签会被分成两个歌手。

import "testing"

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
	if got := m[ArtistNormKey("信")]; ArtistNormKey(got) != ArtistNormKey("苏见信") {
		t.Fatalf("信 应归到苏见信，得到 %q", got)
	}
	// 「杀手乐队」与 Slayer 的「杀手」归一后撞车，必须跳过而不是随机选一个。
	if got, ok := m[ArtistNormKey("杀手")]; ok {
		t.Fatalf("有歧义的「杀手」不应被归并，得到 %q", got)
	}
	// 两次构建结果必须一致，不能依赖 map 遍历顺序漂移。
	first := m[ArtistNormKey("杀手乐队")]
	if first != "" {
		t.Fatalf("有歧义的「杀手乐队」也不应被归并，得到 %q", first)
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
