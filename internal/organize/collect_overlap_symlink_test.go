package organize

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// 待整理目录配置为软链、目标音乐库用真实路径配置时，逻辑前缀不包含 Root，
// 但真实路径包含；嵌套过滤必须按真实路径生效，库内曲目不能被当成待整理源。
func TestCollectExcludesRootInsideSymlinkedInbox(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()

	base := t.TempDir()
	realInbox := filepath.Join(base, "pool", "inbox")
	root := filepath.Join(realInbox, "library")
	if err := os.MkdirAll(filepath.Join(root, "已有专辑"), 0o755); err != nil {
		t.Fatal(err)
	}
	fresh := filepath.Join(realInbox, "new.mp3")
	existing := filepath.Join(root, "已有专辑", "existing.mp3")
	for _, p := range []string{fresh, existing} {
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	logicalInbox := filepath.Join(base, "inbox-link")
	if err := os.Symlink(realInbox, logicalInbox); err != nil {
		t.Skipf("当前系统不允许创建软链: %v", err)
	}
	cfg := map[string]any{"organize": map[string]any{"inbox": logicalInbox, "root": root}}
	res, err := Collect(configFromMap(cfg), 10)
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(logicalInbox, "new.mp3")
	if len(res.Items) != 1 || filepath.Clean(res.Items[0].Src) != filepath.Clean(want) {
		t.Fatalf("只应规划库外的新文件 %s，实际 %+v", want, res.Items)
	}
	if res.Total != 1 {
		t.Fatalf("库内曲目不应计入待整理总数，实际 Total=%d", res.Total)
	}
	joined := strings.Join(res.Warnings, "|")
	if !strings.Contains(joined, "目标音乐库") || !strings.Contains(joined, "待整理") {
		t.Fatalf("软链待整理根嵌套真实库根时必须提示警告，实际 %v", res.Warnings)
	}
}

// 待整理目录是软链且实际指向音乐库本身：字面路径不同，但真实路径相同，
// 必须全部过滤并从警告里提示，不能把整个音乐库当待整理目录。
func TestCollectExcludesAllLibraryAudioWhenInboxAliasesRoot(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()

	base := t.TempDir()
	root := filepath.Join(base, "library")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	existing := filepath.Join(root, "existing.mp3")
	if err := os.WriteFile(existing, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	logicalInbox := filepath.Join(base, "inbox-link")
	if err := os.Symlink(root, logicalInbox); err != nil {
		t.Skipf("当前系统不允许创建软链: %v", err)
	}
	cfg := map[string]any{"organize": map[string]any{"inbox": logicalInbox, "root": root}}
	res, err := Collect(configFromMap(cfg), 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Items) != 0 || res.Total != 0 {
		t.Fatalf("真实路径相同的库内曲目必须全部过滤，实际 Items=%+v Total=%d", res.Items, res.Total)
	}
	if len(res.Warnings) == 0 || !strings.Contains(strings.Join(res.Warnings, "|"), "目标音乐库") {
		t.Fatalf("应提示目标库嵌套关系，实际 %v", res.Warnings)
	}
}

// Windows 盘符/目录大小写不敏感：Inbox 用大写别名、Root 用小写真实路径时，
// insideDir 也必须识别嵌套关系并过滤库内曲目。
func TestCollectExcludesRootInsideInboxCaseAlias(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("仅验证 Windows 大小写不敏感路径语义")
	}
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()

	base := t.TempDir()
	inbox := filepath.Join(base, "inboxcase")
	root := filepath.Join(inbox, "library")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	fresh := filepath.Join(inbox, "new.mp3")
	existing := filepath.Join(root, "existing.mp3")
	for _, p := range []string{fresh, existing} {
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	aliasInbox := strings.ToUpper(inbox)
	if aliasInbox == inbox {
		t.Fatalf("测试路径未产生大小写差异：%s", inbox)
	}
	cfg := map[string]any{"organize": map[string]any{"inbox": aliasInbox, "root": root}}
	res, err := Collect(configFromMap(cfg), 10)
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(aliasInbox, "new.mp3")
	if len(res.Items) != 1 || filepath.Clean(res.Items[0].Src) != filepath.Clean(want) {
		t.Fatalf("大小写别名下只应规划库外新文件 %s，实际 %+v", want, res.Items)
	}
	if res.Total != 1 {
		t.Fatalf("大小写别名下的库内曲目不应计入总数，实际 Total=%d", res.Total)
	}
	if !strings.Contains(strings.Join(res.Warnings, "|"), "目标音乐库") {
		t.Fatalf("大小写别名下应提示目标库嵌套关系，实际 %v", res.Warnings)
	}
}
