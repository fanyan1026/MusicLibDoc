package store

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

func TestConfigAllowedSymlinkDirsSync(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	InitPathsForTest()
	root := t.TempDir()
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "inside.mp3"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "song.mp3"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "album")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("当前系统不允许创建软链: %v", err)
	}
	t.Cleanup(func() { _ = os.Remove(link) })

	cfg := LoadConfig()
	cfg["music_dirs"] = []interface{}{root}
	cfg["allowed_symlink_dirs"] = []interface{}{outside}
	if err := SaveConfig(cfg); err != nil {
		t.Fatalf("保存配置失败：%v", err)
	}
	if !SafeInsideLoose(filepath.Join(link, "song.mp3"), []string{root}) {
		t.Fatal("保存 allowed_symlink_dirs 后库内软链专辑应放行")
	}

	// 清除内存缓存与路径快照后重新从磁盘加载同样生效，不依赖同进程保存时的内存状态。
	setAllowedSymlinkTargets(nil)
	cfgCacheMu.Lock()
	cfgCache = nil
	cfgCacheMu.Unlock()
	reloaded := LoadConfig()
	if dirs := core.ParseStringList(reloaded["allowed_symlink_dirs"]); len(dirs) != 1 || dirs[0] != outside {
		t.Fatalf("重新加载配置应解析 allowed_symlink_dirs，实际 %v", reloaded["allowed_symlink_dirs"])
	}
	if !SafeInsideLoose(filepath.Join(link, "song.mp3"), []string{root}) {
		t.Fatal("加载配置后 allowed_symlink_dirs 应同步到路径校验")
	}

	// 撤销授权立即生效，避免残留白名单让旧软链继续可写。
	cfg["allowed_symlink_dirs"] = []interface{}{}
	if err := SaveConfig(cfg); err != nil {
		t.Fatalf("撤销授权保存失败：%v", err)
	}
	if SafeInsideLoose(filepath.Join(link, "song.mp3"), []string{root}) {
		t.Fatal("撤销 allowed_symlink_dirs 后库内软链专辑不得继续放行")
	}
}

// 抑制点本身也要有最低质量门槛：不允许裸 #nosec，必须写规则 ID 和可核对理由。
// 这样 gosec 仍能报出真实问题，同时把“受控抑制”与“偷懒静音”区分开。
func TestNosecAnnotationsAreScoped(t *testing.T) {
	root := filepath.Dir(filepath.Dir(filepath.Dir(mustCallerFile(t))))
	count := 0
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "dist", "node_modules", "testdata":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for i, line := range strings.Split(string(data), "\n") {
			if !strings.Contains(line, "#nosec") {
				continue
			}
			count++
			after := strings.TrimSpace(line[strings.Index(line, "#nosec")+len("#nosec"):])
			fields := strings.Fields(after)
			if len(fields) == 0 || !strings.HasPrefix(fields[0], "G") || len(fields[0]) < 4 {
				t.Errorf("%s:%d 抑制缺少规则 ID: %s", path, i+1, line)
				continue
			}
			sep := strings.Index(after, "--")
			if sep < 0 || strings.TrimSpace(after[sep+2:]) == "" {
				t.Errorf("%s:%d 抑制缺少理由: %s", path, i+1, line)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if count == 0 {
		t.Fatal("没有找到任何 #nosec，策略测试失效")
	}
	t.Logf("已检查 %d 个带规则 ID 与理由的抑制点", count)
}

func mustCallerFile(t *testing.T) string {
	t.Helper()
	// go test 的工作目录是包目录，因此 ../.. 就是仓库根；不依赖编译期绝对路径。
	abs, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(abs, "internal", "store", "path", "safe_path.go")
}

// 白名单目录本身是指向 / 的软链时，保存配置必须把它过滤掉。
func TestSanitizeConfigDropsFilesystemRootSymlinkWhitelist(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("不在 Windows 临时目录创建指向盘根的链接，避免清理阶段沿链接遍历整盘")
	}
	root := t.TempDir()
	link := filepath.Join(root, "root-link")
	if err := os.Symlink(string(os.PathSeparator), link); err != nil {
		t.Skipf("当前系统不允许创建软链: %v", err)
	}
	t.Cleanup(func() {
		_ = os.Remove(link)
		setAllowedSymlinkTargets(nil)
	})
	patch := SanitizeConfigPatch(Obj{"allowed_symlink_dirs": []interface{}{link}})
	dirs, _ := patch["allowed_symlink_dirs"].([]interface{})
	if len(dirs) != 0 {
		t.Fatalf("保存配置时应过滤指向文件系统根的白名单项，实际 %v", dirs)
	}
}

func TestPatchMusicDirsKeepsDanglingAllowedSymlink(t *testing.T) {
	dir := t.TempDir()
	link := filepath.Join(dir, "offline-pool-link")
	t.Cleanup(func() { _ = os.Remove(link) })
	if err := os.Symlink(filepath.Join(dir, "not-mounted"), link); err != nil {
		t.Skipf("当前系统不允许创建软链: %v", err)
	}
	if ValidMusicDir(link) {
		t.Fatal("悬空软链不能作为当前可用的音乐目录")
	}
	out := Obj{}
	patchMusicDirs(Obj{"allowed_symlink_dirs": []interface{}{link}}, out)
	dirs := core.ParseStringList(out["allowed_symlink_dirs"])
	if len(dirs) != 1 || dirs[0] != filepath.Clean(link) {
		t.Fatalf("保存设置时应保留待挂载的悬空白名单软链，实际 %v", dirs)
	}
}

// sameFilePath 按文件身份比较两个路径。
func sameFilePath(a, b string) bool {
	ai, err := os.Stat(a)
	if err != nil {
		return false
	}
	bi, err := os.Stat(b)
	if err != nil {
		return false
	}
	return os.SameFile(ai, bi)
}

func TestRootPolicyForConfig(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	policy := RootPolicyForConfig(Obj{
		"music_dirs":           []interface{}{root},
		"allowed_symlink_dirs": []interface{}{outside},
	})
	if dec := policy.CheckStrict(filepath.Join(root, "song.flac")); !dec.Allow {
		t.Fatalf("配置根内路径应放行: %+v", dec)
	}
	if dec := policy.CheckStrict(filepath.Join(outside, "song.flac")); dec.Allow {
		t.Fatalf("白名单目录不是音乐根，严格模式不应放行: %+v", dec)
	}
	if got := policy.AllowedSymlinkRoots(); len(got) != 1 || !sameFilePath(got[0], outside) {
		t.Fatalf("白名单快照解析结果不符: %v", got)
	}
}

func TestRootPolicyForRootsUsesConfigAllowedSymlinks(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	link := filepath.Join(root, "linked-album")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("当前系统不允许创建软链: %v", err)
	}
	// 全局白名单保持为空，确保 RootPolicyForRoots 只读取传入的 cfg 快照，
	// 不会误用进程中其他配置版本的全局白名单。
	setAllowedSymlinkTargets(nil)
	t.Cleanup(func() { setAllowedSymlinkTargets(nil) })

	cfg := Obj{
		"music_dirs":           []interface{}{root},
		"allowed_symlink_dirs": []interface{}{outside},
	}
	policy := RootPolicyForRoots(cfg, []string{root})
	if dec := policy.CheckLoose(link); !dec.Allow {
		t.Fatalf("配置快照授权的软链目录应放行: %+v", dec)
	}
	if dec := NewRootPolicy([]string{root}).CheckLoose(link); dec.Allow {
		t.Fatalf("全局白名单为空时不应放行库外软链: %+v", dec)
	}
	setAllowedSymlinkTargets([]string{outside})
	if dec := RootPolicyForRoots(Obj{"music_dirs": []interface{}{root}}, []string{root}).CheckLoose(link); !dec.Allow {
		t.Fatalf("局部配置缺少 allowed_symlink_dirs 时应沿用全局白名单: %+v", dec)
	}
}
