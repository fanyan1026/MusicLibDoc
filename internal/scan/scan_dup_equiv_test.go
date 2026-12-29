package scan

// 判重结果一致性：分组后预计算键的实现必须与「逐对原地比较」完全等价。
import (
	"sort"
	"testing"
)

// naiveSameSong 是判重的参考实现：每对都重新规范化（旧实现写法）。
func naiveSameSong(a, b map[string]any) bool {
	ta, tb := asStr(a["title"]), asStr(b["title"])
	if ta != "" && tb != "" && SameAudioName(ta, tb) {
		return true
	}
	na, nb := asStr(a["name"]), asStr(b["name"])
	return na != "" && nb != "" && SameAudioName(na, nb)
}

func asStr(v interface{}) string {
	s, _ := v.(string)
	return s
}

func naiveDupHits(tracks []map[string]any) []DupHit {
	var out []DupHit
	for _, t := range tracks {
		var others []string
		for _, x := range tracks {
			if asStr(x["id"]) == asStr(t["id"]) {
				continue
			}
			if naiveSameSong(t, x) {
				continue
			}
			others = append(others, asStr(x["name"]))
		}
		if len(others) == 0 {
			continue
		}
		sort.Strings(others)
		out = append(out, DupHit{asStr(t["id"]), others})
	}
	return out
}

func TestDuplicateLyricsMatchesNaive(t *testing.T) {
	names := []struct{ title, name string }{
		{"绿洲", "06. S.H.E - 绿洲.flac"},
		{"绿洲", "6 - 绿洲.flac"},
		{"晴天 (Live)", "01 - 晴天.flac"},
		{"晴天", "晴天.flac"},
		{"雨天", "雨天.flac"},
		{"第一天", "第一天.flac"},
		{"綠洲", "06. S.H.E - 綠洲.flac"},
		{"-", "-"},
		{"", "07 - .flac"},
		{"#1", "06 #1.flac"},
		{"1", "01.flac"},
		{"", ""},
	}
	tracks := make([]map[string]any, 0, len(names))
	for i, n := range names {
		tracks = append(tracks, map[string]any{
			"id": string(rune('a' + i)), "title": n.title, "name": n.name,
			"lrc_path": "x.lrc", "lrc_fp": "same",
		})
	}
	got := duplicateLyrics(tracks)
	want := naiveDupHits(tracks)
	if len(got) != len(want) {
		t.Fatalf("命中数不一致：新实现 %d 条，参考实现 %d 条", len(got), len(want))
	}
	byID := map[string][]string{}
	for _, h := range want {
		byID[h.ID] = h.Others
	}
	for _, h := range got {
		w, ok := byID[h.ID]
		if !ok {
			t.Fatalf("多出命中 %s", h.ID)
		}
		if len(w) != len(h.Others) {
			t.Fatalf("%s 的错配清单长度不一致：%v vs %v", h.ID, h.Others, w)
		}
		for i := range w {
			if w[i] != h.Others[i] {
				t.Fatalf("%s 的错配清单不一致：%v vs %v", h.ID, h.Others, w)
			}
		}
	}
}
