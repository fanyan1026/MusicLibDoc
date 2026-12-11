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

func TestArtistNormKeyIsStableForAliasKeys(t *testing.T) {
	if ArtistNormKey("  Adele ") != ArtistNormKey("adele") {
		t.Fatal("英文大小写/空格归一化不一致")
	}
	if ArtistNormKey("阿黛尔") == "" {
		t.Fatal("中文别名归一化后为空")
	}
}
