package auditmeta

import (
	"regexp"
	"testing"
)

// codeRe 约束稳定码只能是小写 snake_case：前端按码本地化，大小写或空格都会让模板查不到。
var codeRe = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

func TestForPathReturnsRegisteredAction(t *testing.T) {
	cases := []struct {
		path  string
		label string
		code  string
	}{
		{"/api/config", "保存设置", "config_save"},
		{"/api/fix", "启动歌词修复", "fix_lyrics_start"},
		{"/api/fix/quick", "启动一键修复", "fix_quick_start"},
		{"/api/download", "启动歌词匹配", "download_lyrics_start"},
		{"/api/lrc/save", "保存歌词", "lyrics_save"},
		{"/api/track/flag", "标记曲目", "track_flag"},
		{"/api/track/flag-batch", "标记曲目", "track_flag"},
		{"/api/cover/gc", "清理封面缓存", "cover_cache_clear"},
		{"/api/password", "修改登录信息", "account_change"},
		{"/api/job/retry", "重试失败项", "job_retry"},
	}
	for _, c := range cases {
		got := ForPath(c.path)
		if got.Label != c.label || got.Code != c.code {
			t.Errorf("ForPath(%q) = %#v，期望 %q/%q", c.path, got, c.label, c.code)
		}
	}
}

func TestForPathUnknownFallsBackToWriteOp(t *testing.T) {
	for _, path := range []string{
		"",
		"/api/unknown",
		"/api/config/",           // 末尾多一个斜杠就是另一条路径，不能被误认成保存设置
		"/api/track/flag/single", // 只有在册的两条路径共用 track_flag
	} {
		got := ForPath(path)
		if got.Label != "写操作" || got.Code != "write_op" {
			t.Errorf("ForPath(%q) = %#v，期望通用写操作", path, got)
		}
	}
}

func TestCodeForLabelTrimsAndRejectsUnknown(t *testing.T) {
	cases := []struct{ label, want string }{
		{"保存设置", "config_save"},
		{"  保存设置\t", "config_save"}, // 历史记录里可能带空白
		{"恢复损坏配置", "config_restore_corrupt"},
		{"重试失败项", "job_retry"},
		{"写操作", "write_op"},
		{"不存在的动作", ""},
		{"", ""},
		{"保存设置 /api/config", ""}, // 只按整串匹配，不做模糊包含
	}
	for _, c := range cases {
		if got := CodeForLabel(c.label); got != c.want {
			t.Errorf("CodeForLabel(%q) = %q，期望 %q", c.label, got, c.want)
		}
	}
}

// TestActionTablesAreSelfConsistent 守住两张表的双向唯一性：
// 同一个码不能挂两个不同的中文文案，同一个中文文案也不能映射到两个码，
// 否则旧记录回填出来的高亮/文案会随 map 遍历顺序漂移。
func TestActionTablesAreSelfConsistent(t *testing.T) {
	codeToLabel := map[string]string{}
	labelToCode := map[string]string{}

	check := func(table string, label string, a Action) {
		if a.Label == "" {
			t.Errorf("%s[%q] 文案为空", table, label)
		}
		if !codeRe.MatchString(a.Code) {
			t.Errorf("%s[%q] 稳定码 %q 不是小写 snake_case", table, label, a.Code)
		}
		if prev, ok := codeToLabel[a.Code]; ok && prev != a.Label {
			t.Errorf("稳定码 %q 同时对应 %q 和 %q", a.Code, prev, a.Label)
		}
		codeToLabel[a.Code] = a.Label
		if prev, ok := labelToCode[a.Label]; ok && prev != a.Code {
			t.Errorf("文案 %q 同时对应 %q 和 %q", a.Label, prev, a.Code)
		}
		labelToCode[a.Label] = a.Code
	}

	for path, a := range pathActions {
		check("pathActions", path, a)
		if got := ForPath(path); got != a {
			t.Errorf("ForPath(%q) = %#v，与 pathActions 不一致 %#v", path, got, a)
		}
	}
	for label, a := range manualActions {
		check("manualActions", label, a)
		if a.Label != label {
			t.Errorf("manualActions 的键 %q 与文案 %q 不一致（旧记录按文案回填）", label, a.Label)
		}
	}

	for _, a := range pathActions {
		if got := CodeForLabel(a.Label); got != a.Code {
			t.Errorf("CodeForLabel(%q) = %q，期望 %q", a.Label, got, a.Code)
		}
	}
	for label, a := range manualActions {
		if got := CodeForLabel(label); got != a.Code {
			t.Errorf("CodeForLabel(%q) = %q，期望 %q", label, got, a.Code)
		}
	}
}
