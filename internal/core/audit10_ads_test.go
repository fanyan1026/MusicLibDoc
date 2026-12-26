package core

import "testing"

// 无时间轴的真实歌词即使包含「伴奏/首发/翻唱/独家/试听」等普通词也必须保留。
func TestUntimedRealLyricsWithPromoWordsKept(t *testing.T) {
	for _, line := range []string{
		"我愿为你伴奏一生",
		"这是首发的新歌",
		"我们翻唱这首歌",
		"独家记忆在心里",
		"试听这一段旋律",
		"今晚为你弹奏伴奏",
	} {
		if !keepUntimedLine(line) {
			t.Fatalf("真实歌词被误当广告删除：%q", line)
		}
	}
	ads := []string{
		"网易云音乐，听见好时光",
		"QQ音乐，听我想听",
		"独家首发",
		"试听",
		"纯音乐",
		"DJ版",
		"本歌曲来自网易云音乐",
		"未经许可请勿翻唱",
	}
	for _, line := range ads {
		if keepUntimedLine(line) {
			t.Fatalf("推广行应被清理：%q", line)
		}
	}
}

func TestAdHitsIgnoresPromoWordsInsideRealUntimedLyric(t *testing.T) {
	text := "我愿为你伴奏一生\n这是首发的新歌\n我们翻唱这首歌\n独家记忆\n网易云音乐，听见好时光\n"
	if hits := adHits(text); len(hits) != 1 {
		t.Fatalf("只应命中行首平台推广行，实际 %v", hits)
	}
	clean := "我愿为你伴奏一生\n这是首发的新歌\n我们翻唱这首歌\n独家记忆\n"
	if hits := adHits(clean); len(hits) != 0 {
		t.Fatalf("真实歌词不应被判广告：%v", hits)
	}
}
