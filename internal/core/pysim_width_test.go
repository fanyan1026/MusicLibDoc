package core

// PSim 的全半角归一口径（r22 审核轮 P2-06）：标签源给的全角拉丁标题/艺人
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
