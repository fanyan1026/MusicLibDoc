package jobs

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/fsnotify/fsnotify"
)

func TestMarkZombieKeepsSlotsUntilGoroutineExits(t *testing.T) {
	ctx, stop := context.WithCancel(context.Background())
	j := &Job{JobState: jobState{Status: "running"}, ctx: ctx, stop: stop}
	m := &Manager{}
	m.markZombie(j, "超时")
	if j.Status != "cancelling" {
		t.Fatalf("僵尸任务状态=%q，应为 cancelling", j.Status)
	}
	if !j.Cancel || j.AbortMsg == "" {
		t.Fatalf("僵尸任务未标记取消/原因：%+v", j)
	}
	if j.finished.Load() {
		t.Fatal("watchdog 不应替原 goroutine 调用 finish")
	}
	select {
	case <-ctx.Done():
	default:
		t.Fatal("僵尸任务在途请求未被中断")
	}
}

// 音乐根本身是软链时，inotify 必须订阅解析后的真实路径：filepath.Walk 见到软链根
// （Lstat 语义）直接按非目录返回，一个子目录都订阅不到，实时监控等于失效。
// 而事件路径是真实路径，必须映射回配置的逻辑路径，否则 SafeInside/扫描根校验会拒绝。
func TestWatchSymlinkRootSubscribesRealTreeAndMapsBack(t *testing.T) {
	base := t.TempDir()
	realRoot := filepath.Join(base, "pool", "music")
	album := filepath.Join(realRoot, "album")
	if err := os.MkdirAll(album, 0o755); err != nil {
		t.Fatal(err)
	}
	logical := filepath.Join(base, "music-link")
	if err := os.Symlink(realRoot, logical); err != nil {
		t.Skip("当前环境不支持创建符号链接（Windows 需开发者模式或管理员）：" + err.Error())
	}
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		t.Fatal(err)
	}
	defer watcher.Close()

	// 直接订阅软链路径（旧行为）什么都拿不到，这正是需要解析的原因。
	direct := map[string]bool{}
	addWatchTree(watcher, logical, direct, map[string]bool{})
	if len(direct) != 0 {
		t.Fatalf("软链根按字面路径订阅理应拿不到目录，实际 %v", direct)
	}

	roots := &watchRootMap{}
	real := roots.add(logical)
	if real == logical {
		t.Fatal("软链根应解析成真实路径")
	}
	// 后续一律用解析结果拼路径：Windows 的 TEMP 可能是 8.3 短名（RUNNER~1），
	// 解析后会变成长名，再拿短名拼出来的路径去比对会全部落空。
	album = filepath.Join(real, "album")
	watched := map[string]bool{}
	addWatchTree(watcher, real, watched, map[string]bool{})
	if !watched[real] || !watched[album] {
		t.Fatalf("软链根的真实目录树未订阅全：%v", watched)
	}

	first := func(p string) string { return roots.toLogicalAll(p)[0] }
	if got, want := first(filepath.Join(album, "01.flac")), filepath.Join(logical, "album", "01.flac"); got != want {
		t.Fatalf("事件路径应映射回逻辑路径：got %s want %s", got, want)
	}
	if got := first(real); got != logical {
		t.Fatalf("根自身应映射回逻辑路径：%s", got)
	}
	if got := first(filepath.Join(base, "other", "x.flac")); got != filepath.Join(base, "other", "x.flac") {
		t.Fatalf("库外路径不应被改写：%s", got)
	}
}

// 同一个真实目录可以配置两个软链根（例如 /lib 和 /lib2 指向同一存储池）。
// 事件映射必须保留全部逻辑根，否则第二个根下的曲目不会触发增量扫描。
func TestWatchSymlinkMapKeepsAllLogicalRoots(t *testing.T) {
	base := t.TempDir()
	realRoot := filepath.Join(base, "pool", "music")
	if err := os.MkdirAll(realRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	logical1 := filepath.Join(base, "music-link-1")
	logical2 := filepath.Join(base, "music-link-2")
	if err := os.Symlink(realRoot, logical1); err != nil {
		t.Skip("当前环境不支持创建符号链接（Windows 需开发者模式或管理员）：" + err.Error())
	}
	if err := os.Symlink(realRoot, logical2); err != nil {
		t.Skip("当前环境不支持创建符号链接（Windows 需开发者模式或管理员）：" + err.Error())
	}
	roots := &watchRootMap{}
	real := roots.add(logical1)
	if roots.add(logical2) != real {
		t.Fatal("指向同一目录的两个软链根应解析成同一个真实路径")
	}
	// 事件路径是解析后的真实路径（Windows 上长名），不能拿配置时的写法去拼。
	got := roots.toLogicalAll(filepath.Join(real, "album", "01.flac"))
	want := []string{
		filepath.Join(logical1, "album", "01.flac"),
		filepath.Join(logical2, "album", "01.flac"),
	}
	if len(got) != len(want) {
		t.Fatalf("同一真实根的两个逻辑根都要映射：got %v want %v", got, want)
	}
	for _, w := range want {
		found := false
		for _, g := range got {
			if g == w {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("缺少逻辑根映射 %s：got %v", w, got)
		}
	}
}

func TestWatchRuntimeSymlinkMappingAddAndRemove(t *testing.T) {
	real := filepath.Join("pool", "album")
	link1 := filepath.Join("lib", "new-link-1")
	link2 := filepath.Join("lib", "new-link-2")
	m := &watchRootMap{}
	m.addRuntime(real, link1)
	m.addRuntime(real, link2)
	if !m.hasLogical(link1) || !m.hasReal(real) {
		t.Fatal("运行期新增软链应登记映射")
	}
	got := m.toLogicalAll(filepath.Join(real, "01.flac"))
	if len(got) != 2 {
		t.Fatalf("同一目标的两个逻辑别名都应映射：%v", got)
	}
	removed := m.removeLogicalTree(link1)
	if len(removed) != 1 || removed[0].logical != link1 {
		t.Fatalf("删除软链应只移除自己的映射：%+v", removed)
	}
	if m.hasLogical(link1) || !m.hasReal(real) {
		t.Fatal("仍有其它逻辑别名时目标映射不能丢")
	}
	removed = m.removeLogicalTree(link2)
	if len(removed) != 1 || m.hasReal(real) {
		t.Fatal("最后一个逻辑别名删除后目标映射应清空")
	}
}
