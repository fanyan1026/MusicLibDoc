package cue

import "testing"

func TestCueTrackTagUpdatesExtractsFourDigitYear(t *testing.T) {
	cases := []struct {
		date string
		want string
	}{
		{"2004-05-06", "2004"},
		{"2004/5/6", "2004"},
		{"1999", "1999"},
		{"May 2004", "2004"},
		{"20", ""},
		{"未知日期", ""},
	}
	for _, c := range cases {
		sh := &Sheet{Album: "专辑", Artist: "歌手", Date: c.date}
		u := trackTagUpdates(sh, Track{No: 1, Title: "歌"})
		got, has := u["year"]
		if c.want == "" {
			if has {
				t.Fatalf("日期 %q 不应写入 year，实际 %q", c.date, got)
			}
			continue
		}
		if got != c.want {
			t.Fatalf("日期 %q 应提取年份 %q，实际 %q", c.date, c.want, got)
		}
	}
}
