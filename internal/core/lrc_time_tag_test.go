package core

import "testing"

// TestParseTimeTagRange 锁住时间标签范围校验：秒必须 0-59，[mm:70.00] 之类
// 超范围标签必须被丢弃，且不影响同文件其他行/同一行其他合法标签的解析。
func TestParseTimeTagRange(t *testing.T) {
	cases := []struct {
		name  string
		text  string
		want  []float64
		lines []string
	}{
		{name: "正常 59.99", text: "[00:59.99]正常行", want: []float64{59.99}, lines: []string{"正常行"}},
		{name: "70 秒超范围", text: "[00:70.00]非法行", want: nil},
		{name: "99 秒超范围", text: "[01:99.00]非法行", want: nil},
		{name: "负数不是时间标签", text: "[-1:00.00]非法行", want: nil},
		{name: "合法行不被非法行影响", text: "[00:05.00]第一行\n[00:70.00]第二行\n[00:59.99]第三行",
			want: []float64{5, 59.99}, lines: []string{"第一行", "第三行"}},
		{name: "同一行内非法标签只丢弃自身", text: "[00:10.00][00:70.00]正文",
			want: []float64{10}, lines: []string{"正文"}},
		{name: "两位小数按百分秒", text: "[01:02.50]正文", want: []float64{62.5}, lines: []string{"正文"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := parseText(c.text)
			if len(p.Entries) != len(c.want) {
				t.Fatalf("解析到 %d 条时间轴，期望 %d 条：%+v", len(p.Entries), len(c.want), p.Entries)
			}
			for i, want := range c.want {
				if p.Entries[i].Start != want {
					t.Fatalf("第 %d 条时间 = %v，期望 %v", i, p.Entries[i].Start, want)
				}
				if i < len(c.lines) && p.Entries[i].Text != c.lines[i] {
					t.Fatalf("第 %d 条正文 = %q，期望 %q", i, p.Entries[i].Text, c.lines[i])
				}
			}
		})
	}
}
