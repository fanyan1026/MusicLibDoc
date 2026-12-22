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

// 文件名还原曲名时，扫描准入之外但产品会遇到的容器扩展名也要剥掉。
func TestTrackFullTitleStripsAudioExtensions(t *testing.T) {
	for _, name := range []string{
		"晴天.flac", "晴天.mp3", "晴天.m4a", "晴天.m4b", "晴天.mp4",
		"晴天.wav", "晴天.ape", "晴天.ogg", "晴天.oga", "晴天.opus",
		"晴天.aac", "晴天.wma", "晴天.asf", "晴天.dsf", "晴天.dff",
		"晴天.wv", "晴天.tta",
	} {
		track := map[string]any{"name": name, "artist": "周杰伦", "title": "晴天"}
		if got := trackFullTitle(track); got != "晴天" {
			t.Fatalf("%s 应剥成 晴天，实际 %s", name, got)
		}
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
		track := map[string]any{"name": c.name, "artist": "周杰伦", "title": "晴天"}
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
	track := map[string]any{"title": "晴天", "artist": "周杰伦", "duration": 0}
	c := &Candidate{Title: "晴天", Artist: "周杰伦", Duration: 0}
	if got := ScoreCandidatePy(track, c); math.Abs(got-100) > 0.2 {
		t.Fatalf("标题/艺人都满分的候选在时长缺失时应接近 100，实际 %v", got)
	}
}

// TestPSimNonLatin 纯西里尔/泰文标题不能被滤成空串：两边都空时 PSim 会退成
// 0（拿不到歌词），或按 difflib 语义变 1.0（不同歌互相满分）。
func TestPSimNonLatin(t *testing.T) {
	if v := PSim("Группа крови", "Группа крови"); v < 0.99 {
		t.Fatalf("同一条西里尔标题应近似 1，实际 %.3f", v)
	}
	if v := PSim("Группа крови", "Звезда по имени Солнце"); v > 0.5 {
		t.Fatalf("不同西里尔标题不能高分，实际 %.3f", v)
	}
	if v := PSim("สวัสดีชาวโลก", "ราตรีสวัสดิ์"); v > 0.5 {
		t.Fatalf("不同泰文标题不能高分，实际 %.3f", v)
	}
}
