package albummeta

import "testing"

func TestAlbumMetaKey(t *testing.T) {
	cases := map[string]string{
		"七里香":                   "七里香",
		"七里香 (2004)":            "七里香",
		"The Wall [Remastered]": "thewall",
		"":                      "",
	}
	for in, want := range cases {
		if got := AlbumMetaKey(in); got != want {
			t.Errorf("AlbumMetaKey(%q)=%q，应为 %q", in, got, want)
		}
	}
}

func TestOverlapTitles(t *testing.T) {
	hit, localRate, remoteRate := OverlapTitles(
		[]string{"晴天", "七里香", "搁浅", ""},
		[]string{"晴天", "七里香", "夜曲"},
	)
	if hit != 2 {
		t.Fatalf("命中数=%d，应为 2", hit)
	}
	if localRate < 0.66 || localRate > 0.67 {
		t.Fatalf("本地命中率=%v，应约为 2/3", localRate)
	}
	if remoteRate < 0.66 || remoteRate > 0.67 {
		t.Fatalf("平台覆盖率=%v，应约为 2/3", remoteRate)
	}
	if h, l, r := OverlapTitles(nil, []string{"晴天"}); h != 0 || l != 0 || r != 0 {
		t.Fatalf("空本地表应返回 0/0/0，实际 %d/%v/%v", h, l, r)
	}
}

func TestUniqAlbumsByName(t *testing.T) {
	in := []AlbumItem{
		{Source: "网易云", ID: "1", Name: "七里香 (2004)", Artist: "周杰伦", Year: 2004},
		{Source: "网易云", ID: "1b", Name: "七里香", Artist: "周杰伦", Year: 2004},
		{Source: "QQ音乐", ID: "2", Name: "七里香", Artist: "周杰伦", Year: 2004},
		{Source: "网易云", ID: "", Name: "无 ID", Artist: "周杰伦"},
	}
	got := UniqAlbumsByName(in)
	if len(got) != 2 {
		t.Fatalf("去重后应有 2 条，实际 %d：%+v", len(got), got)
	}
	if got[0].ID != "1" || got[1].Source != "QQ音乐" {
		t.Fatalf("去重顺序或来源不对：%+v", got)
	}
}

func TestAlbumPlatformAllowedAndOrDefaultInt(t *testing.T) {
	if !AlbumPlatformAllowed(nil, "网易云") {
		t.Fatal("未指定平台时应全部允许")
	}
	if !AlbumPlatformAllowed([]string{"QQ音乐", "网易云"}, "网易云") {
		t.Fatal("命中平台应允许")
	}
	if AlbumPlatformAllowed([]string{"QQ音乐"}, "网易云") {
		t.Fatal("未命中平台不应允许")
	}
	if OrDefaultInt(0, 3) != 3 {
		t.Fatal("0 应回退默认值")
	}
	if OrDefaultInt(5, 3) != 5 {
		t.Fatal("非 0 应保留原值")
	}
}

func TestSizeScore(t *testing.T) {
	cases := []struct {
		tr, size int
		want     float64
	}{
		{10, 10, 1.0},
		{10, 12, 0.6},
		{10, 15, 0.2},
		{10, 20, 0},
		{0, 10, 0},
		{10, 0, 0},
	}
	for _, c := range cases {
		if got := sizeScore(c.tr, c.size); got != c.want {
			t.Errorf("sizeScore(%d,%d)=%v，应为 %v", c.tr, c.size, got, c.want)
		}
	}
}

func TestSimilarTitleAndBracketHead(t *testing.T) {
	if !similarTitle("Shape of You", "Shape of You (Live)") {
		t.Fatal("同一首歌的 Live 版本应判为相似")
	}
	if similarTitle("晴天", "夜曲") {
		t.Fatal("不同歌曲不应判为相似")
	}
	if got := splitBracketHead("Song (Live) "); got != "Song " {
		t.Fatalf("splitBracketHead=%q", got)
	}
	if got := splitBracketHead("无括注"); got != "无括注" {
		t.Fatalf("无括注应原样返回，实际 %q", got)
	}
}

func TestLimitStrings(t *testing.T) {
	in := []string{"a", "b", "c"}
	if got := limitStrings(in, 2); len(got) != 2 || got[1] != "b" {
		t.Fatalf("limitStrings=%v", got)
	}
	if got := limitStrings(in, 5); len(got) != 3 {
		t.Fatalf("上限大于长度时不应截断：%v", got)
	}
}
