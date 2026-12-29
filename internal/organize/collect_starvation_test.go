package organize

// 回归：待整理目录里前 N 个都是被 cue 指向的整轨时，后面的普通文件不能饿死。
// 旧实现先按 limit 截前 500 个音频、再过滤整轨，这批被整批丢掉后每次预览都
// 重复同一批，普通文件永远整理不到。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func TestCollectDoesNotStarveAfterCueTracks(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()

	inbox := t.TempDir()
	root := t.TempDir()
	// a/b/c 三首都是各自 .cue 指向的整轨；z.mp3 是唯一能整理的普通文件。
	for _, n := range []string{"a.flac", "b.flac", "c.flac", "z.mp3"} {
		if err := os.WriteFile(filepath.Join(inbox, n), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, n := range []string{"a", "b", "c"} {
		cueText := "FILE \"" + n + ".flac\" WAVE\nTRACK 01 AUDIO\nINDEX 01 00:00:00\n"
		if err := os.WriteFile(filepath.Join(inbox, n+".cue"), []byte(cueText), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cfg := map[string]any{"organize": map[string]any{
		"inbox": inbox,
		"root":  root,
	}}

	res, err := Collect(configFromMap(cfg), 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Items) != 1 {
		t.Fatalf("规划 %d 项，想要 1 项（z.mp3）", len(res.Items))
	}
	if got := filepath.Base(res.Items[0].Src); got != "z.mp3" {
		t.Fatalf("规划到 %q，想要 z.mp3：整轨过滤后必须补足后续合格文件", got)
	}
	if res.Total != 1 {
		t.Fatalf("合格总数 = %d，想要 1（3 首整轨不算合格）", res.Total)
	}
	if res.Truncated() {
		t.Fatal("1 个合格文件、上限 1，不该报告截断")
	}
}

func TestCollectCountsBeyondLimit(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()

	inbox := t.TempDir()
	root := t.TempDir()
	for _, n := range []string{"1.mp3", "2.mp3", "3.mp3"} {
		if err := os.WriteFile(filepath.Join(inbox, n), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cfg := map[string]any{"organize": map[string]any{"inbox": inbox, "root": root}}
	res, err := Collect(configFromMap(cfg), 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Items) != 2 || res.Total != 3 || !res.Truncated() {
		t.Fatalf("项数 %d、总数 %d、截断 %v，想要 2/3/true", len(res.Items), res.Total, res.Truncated())
	}
}

// 目标音乐库嵌在待整理目录里面时，库内文件绝不能被规划成待整理源；
// 同时要给出反向嵌套警告，提醒用户把两个目录拆开。
func TestCollectExcludesRootInsideInbox(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()

	base := t.TempDir()
	inbox := filepath.Join(base, "inbox")
	root := filepath.Join(inbox, "library")
	if err := os.MkdirAll(filepath.Join(root, "已有专辑"), 0o755); err != nil {
		t.Fatal(err)
	}
	fresh := filepath.Join(inbox, "new.mp3")
	existing := filepath.Join(root, "已有专辑", "existing.mp3")
	for _, p := range []string{fresh, existing} {
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cfg := map[string]any{"organize": map[string]any{"inbox": inbox, "root": root}}
	res, err := Collect(configFromMap(cfg), 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Items) != 1 || filepath.Clean(res.Items[0].Src) != filepath.Clean(fresh) {
		t.Fatalf("只应规划库外的新文件 %s，实际 %+v", fresh, res.Items)
	}
	if res.Total != 1 {
		t.Fatalf("库内曲目不应计入待整理总数，实际 Total=%d", res.Total)
	}
	joined := strings.Join(res.Warnings, "|")
	if !strings.Contains(joined, "目标音乐库") || !strings.Contains(joined, "待整理") {
		t.Fatalf("目标库嵌套在待整理目录内时必须提示警告，实际 %v", res.Warnings)
	}
}
