package core

import (
	"math"
	"testing"
)

// 纯假名/谚文不能被滤成空串后互判 1.0。
func TestPSimKeepsKanaHangul(t *testing.T) {
	if v := PSim("봄날", "따라해"); v > 0.5 {
		t.Fatalf("两首不同的韩文歌相似度过高：%v", v)
	}
	if v := PSim("ひまわり", "さくら"); v > 0.5 {
		t.Fatalf("两首不同的日文歌相似度过高：%v", v)
	}
	if v := PSim("봄날", "봄날"); v < 0.99 {
		t.Fatalf("同一韩文标题应接近 1：%v", v)
	}
	if v := PSim("ひまわり", "ひまわり"); v < 0.99 {
		t.Fatalf("同一日文标题应接近 1：%v", v)
	}
	if v := PSim("!!!", "？？？"); v != 0 {
		t.Fatalf("双方过滤后为空应返回 0，实际 %v", v)
	}
}

// 全角连字符/间隔号后的歌手名也要剥掉。
func TestArtistSuffixFullWidth(t *testing.T) {
	cases := []struct {
		name string
		want string
	}{
		{"晴天－周杰伦.flac", "晴天"},
		{"晴天·周杰伦.flac", "晴天"},
		{"晴天—周杰伦.flac", "晴天"},
	}
	for _, c := range cases {
		track := Obj{"name": c.name, "artist": "周杰伦", "title": "晴天"}
		if got := trackFullTitle(track); got != c.want {
			t.Fatalf("%s 应剥成 %s，实际 %s", c.name, c.want, got)
		}
	}
}

// 英文 cantonese 标签要能识别，才能参与语言判定。
func TestCantoneseTag(t *testing.T) {
	if got := canonicalLanguage("Cantonese"); got != "cantonese" {
		t.Fatalf("cantonese 应归一为 cantonese，实际 %s", got)
	}
	if !langTagRe.MatchString("this is a Cantonese version") {
		t.Fatal("langTagRe 应识别英文 cantonese")
	}
}

// 时长缺失时按剩余两项归一，不再固定吃 0.6 的惩罚。
func TestDurationMissingRenormalized(t *testing.T) {
	track := Obj{"title": "晴天", "artist": "周杰伦", "duration": 0}
	c := &Candidate{Title: "晴天", Artist: "周杰伦", Duration: 0}
	if got := ScoreCandidatePy(track, c); math.Abs(got-100) > 0.2 {
		t.Fatalf("标题/艺人都满分的候选在时长缺失时应接近 100，实际 %v", got)
	}
}
