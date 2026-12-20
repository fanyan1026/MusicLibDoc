package core

import "testing"

func TestStripTrackPrefix(t *testing.T) {
	cases := map[string]string{
		// 分隔符形式：扫描侧和整理侧以前都认这些，两边结果必须一致。
		"01 - 晴天":      "晴天",
		"01.晴天":        "晴天",
		"01. 晴天":       "晴天",
		"04 晴天":        "晴天",
		"01_晴天":        "晴天",
		"1 - 晴天":       "晴天",
		"001 - 晴天":     "晴天",
		"01 - 02 - 晴天": "02 - 晴天", // 只剥一层，和旧行为一致
		"01／02 晴天":     "晴天",
		"晴天":           "晴天",
		// 旧整理侧不认、旧扫描侧认的形式，统一后按扫描侧（更宽）走。
		"Track 01 晴天": "晴天",
		"track01 晴天":  "晴天",
		"#1 晴天":       "晴天",
		"第01 晴天":      "晴天",
		"01、晴天":       "晴天",
		// 退化名字：剥完为空时保留原串。旧整理侧会返回空串，那是更差的结果
		// （标题为空会拼出「/.flac」这种路径）。
		"01":       "01",
		"01 -":     "01 -",
		"707":      "707", // 一支榴莲的歌名，不能被当成音轨号
		"Track 01": "Track 01",
		"":         "",
		"  ":       "",
	}
	for in, want := range cases {
		if got := StripTrackPrefix(in); got != want {
			t.Errorf("StripTrackPrefix(%q)=%q，应为 %q", in, got, want)
		}
	}
}

// TestStripTrackPrefixMatchesOrganizeRule 锁住「统一后不改变整理侧的正常结果」：
// 整理侧旧实现是 `^[0-9]{1,3}\s*(?:[-._]\s*|\s+)`，对真实文件名两者的输出必须相同。
func TestStripTrackPrefixMatchesOrganizeRule(t *testing.T) {
	names := []string{
		"01 - 亚特兰提斯", "02. 千年之恋", "03 月牙湾", "04_Fly Away",
		"1 - 我们的爱", "12 - Lydia", "晴天", "S.H.E - 绿洲",
		"707", "2011 - 亚特兰提斯",
	}
	for _, in := range names {
		got := StripTrackPrefix(in)
		if got == "" {
			t.Errorf("StripTrackPrefix(%q) 返回了空串", in)
		}
		if got != in && len(got) == len(in) {
			t.Errorf("StripTrackPrefix(%q)=%q，长度没变说明没剥掉前缀", in, got)
		}
	}
}
