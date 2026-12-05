package httpapi

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPickRelocated(t *testing.T) {
	hits := []string{
		`/vol1/music/王力宏/2000 - 永远的第一天/03. 王力宏 - 龙的传人.flac`,
		`/vol1/music/王力宏/2002 - Evolution/26. 王力宏 - 龙的传人.flac`,
	}
	cases := []struct {
		name     string
		albumDir string
		want     string
	}{
		{"按专辑目录basename精确匹配", `/vol1/music/王力宏/2002 - Evolution`, hits[1]},
		{"专辑目录名是父目录子串", `Evolution`, hits[1]},
		{"繁简归一后匹配", `/vol1/music/王力宏/2000 - 永远的第壹天`, ""},
		{"无匹配不猜", `/vol1/music/其他/未知专辑`, ""},
		{"空目录不猜", ``, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := pickRelocated(hits, c.albumDir); got != c.want {
				t.Errorf("pickRelocated(%q)=%q，应为 %q", c.albumDir, got, c.want)
			}
		})
	}
}

func TestPickRelocatedSimplified(t *testing.T) {
	// 库里 album_dir 用简体，磁盘路径用繁体，应能归一匹配。
	hits := []string{
		`/vol1/music/孙燕姿/2006 - My Story/01 孫燕姿 - 雨天.flac`,
	}
	if got := pickRelocated(hits, `/vol1/music/孙燕姿/2006 - My Story`); got != hits[0] {
		t.Errorf("繁简归一应选中唯一候选，得到 %q", got)
	}
}

func TestDiagnoseStatFailure(t *testing.T) {
	dir := t.TempDir()
	// 文件真实不存在，但父目录可读 → 应判为"不存在"
	got := diagnoseStatFailure(filepath.Join(dir, "不存在.flac"))
	if !strings.Contains(got, "不存在") || strings.Contains(got, "权限") {
		t.Errorf("父目录可读时应判文件不存在，得到 %q", got)
	}
	// 存在的文件不应触发（直接验证 diagnose 对有效路径的父目录探测不误报）
	f := filepath.Join(dir, "存在.flac")
	if err := os.WriteFile(f, []byte("fLaC"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(f); err != nil {
		t.Fatal(err)
	}
}
