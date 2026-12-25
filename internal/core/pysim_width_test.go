package core

// PSim 的全半角归一口径：标签源给的全角拉丁标题/艺人
// （`ＴＯＫＹＯ` / `ＤＲＥＡＭ`）必须和 ASCII 侧判成同一个串，否则相似度直接归零，
// TitleSim/ScoreCandidatePy 会把正确候选压到阈值以下。

import "testing"

func TestPSimFoldsFullWidth(t *testing.T) {
	cases := []struct {
		a, b string
		want float64
	}{
		{"ＴＯＫＹＯ", "TOKYO", 1},    // 全角拉丁 vs ASCII
		{"ＤＲＥＡＭ", "dream", 1},    // 全角 + 大小写
		{"１２３", "123", 1},        // 全角数字
		{"ﾊﾛｰ", "ハロー", 1},        // 半角假名 vs 全角假名
		{"东京", "东京", 1},          // 汉字不受折叠影响
		{"ＧＲＯＵＰ", "Группа", 0.5}, // 折叠不该把不同文字拉近（只做上限断言）
		{"ＴＯＫＹＯ ＤＲＥＡＭ", "TOKYO DREAM", 1},
	}
	for _, c := range cases {
		got := PSim(c.a, c.b)
		if c.want == 1 {
			if got < 0.99 {
				t.Errorf("PSim(%q,%q)=%.3f，期望 1", c.a, c.b, got)
			}
			continue
		}
		if got > c.want {
			t.Errorf("PSim(%q,%q)=%.3f，期望 <= %.3f", c.a, c.b, got, c.want)
		}
	}
}

// 折叠必须幂等：归一链重复执行不能二次变形（Narrow 对已折叠串是恒等的）。
func TestFoldWidthIdempotent(t *testing.T) {
	for _, s := range []string{"ＴＯＫＹＯ", "ﾊﾛｰ", "东京", "ＡＢＣ１２３", ""} {
		once := FoldWidth(s)
		if twice := FoldWidth(once); twice != once {
			t.Errorf("FoldWidth 不幂等：%q → %q → %q", s, once, twice)
		}
	}
}

// TitleSim 走 PSim，全角版本说明也要能匹配上。
func TestTitleSimFullWidthBracket(t *testing.T) {
	if v := TitleSim("ＴＯＫＹＯ（Live）", "TOKYO (Live)"); v < 0.99 {
		t.Fatalf("全角括号/标题应判同：%.3f", v)
	}
}

func TestTitleSimEmptyTitleNoFreeVersionScore(t *testing.T) {
	if v := TitleSim("", "晴天"); v != 0 {
		t.Fatalf("空标题对非空候选应为 0，实际 %.3f", v)
	}
	if v := TitleSim("  ", "晴天 (Live)"); v != 0 {
		t.Fatalf("空白标题对非空候选应为 0，实际 %.3f", v)
	}
	if v := TitleSim("", ""); v != 0 {
		t.Fatalf("双方空标题应为 0，实际 %.3f", v)
	}
	if v := TitleSim("(Live)", "(Live)"); v < 0.99 {
		t.Fatalf("纯括号标题应可整串比较：%.3f", v)
	}
	// 正常标题对缺版本说明的候选仍保持原有 0.6 版本权重，不改变既有打分口径。
	if v := TitleSim("晴天", "晴天 (Live)"); v < 0.59 || v > 0.61 {
		t.Fatalf("普通标题 vs Live 候选应约 0.60，实际 %.3f", v)
	}
}

func TestScoreCandidatePenalizesVersionConflict(t *testing.T) {
	track := map[string]any{"title": "晴天", "artist": "周杰伦", "duration": 269.0}
	studio := &Candidate{Source: "LRCLIB", Title: "晴天", Artist: "周杰伦", Duration: 269}
	live := &Candidate{Source: "LRCLIB", Title: "晴天 (Live)", Artist: "周杰伦", Duration: 269}
	remix := &Candidate{Source: "LRCLIB", Title: "晴天 (Remix)", Artist: "周杰伦", Duration: 269}
	if got := ScoreCandidatePy(track, studio); got < 99 {
		t.Fatalf("同版本候选应接近满分，实际 %.1f", got)
	}
	if got := ScoreCandidatePy(track, live); got >= 65 {
		t.Fatalf("录音室标题对 Live 候选应因版本冲突低于 65 分线，实际 %.1f", got)
	}
	if got := ScoreCandidatePy(track, remix); got >= 65 {
		t.Fatalf("录音室标题对 Remix 候选应因版本冲突低于 65 分线，实际 %.1f", got)
	}
	// 两边都带同一版本词时不触发版本冲突惩罚。
	liveTrack := map[string]any{"title": "晴天 (Live)", "artist": "周杰伦", "duration": 269.0}
	if got := ScoreCandidatePy(liveTrack, live); got < 99 {
		t.Fatalf("同版本 Live 候选应接近满分，实际 %.1f", got)
	}
	liveRemix := &Candidate{Source: "LRCLIB", Title: "晴天 (Live Remix)", Artist: "周杰伦", Duration: 269}
	if got := ScoreCandidatePy(liveTrack, liveRemix); got >= ScoreCandidatePy(liveTrack, live) {
		t.Fatalf("Live 与 Live Remix 应有版本差异，实际 %.1f", got)
	}
	// 中文紧贴版本词、全角括号也要命中；普通括号副标题不能被误判。
	for _, title := range []string{"晴天 (Live版)", "晴天（Ｌｉｖｅ版）", "晴天 (Remix版)"} {
		c := &Candidate{Source: "LRCLIB", Title: title, Artist: "周杰伦", Duration: 269}
		if got := ScoreCandidatePy(track, c); got >= 65 {
			t.Fatalf("%q 应被版本冲突惩罚压到 65 分以下，实际 %.1f", title, got)
		}
	}
	notVersion := &Candidate{Source: "LRCLIB", Title: "晴天 (Alive)", Artist: "周杰伦", Duration: 269}
	if got := ScoreCandidatePy(track, notVersion); got <= 65 {
		t.Fatalf("不含独立版本词的括号副标题不应触发版本惩罚，实际 %.1f", got)
	}
}
