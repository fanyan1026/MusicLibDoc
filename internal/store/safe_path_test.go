package store

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

// SafeInside 是 G304/G703 抑制点的共同前置校验：只要它能把越界路径挡住，
// 那些“路径来自已入库记录/音乐根目录枚举”的抑制才有依据，而不是无条件放行。
func TestSafeInsideFiltersFilesystemRootMusicDir(t *testing.T) {
	outside := t.TempDir()
	file := filepath.Join(outside, "song.mp3")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	roots := []string{"/", string(os.PathSeparator)}
	if filepath.VolumeName(outside) != "" {
		roots = append(roots, filepath.VolumeName(outside)+string(os.PathSeparator))
	}
	for _, root := range roots {
		if SafeInside(file, []string{root}) {
			t.Fatalf("根目录 %q 不能作为音乐根放行任意路径", root)
		}
		if literalInside(file, []string{root}) {
			t.Fatalf("根目录 %q 不能作为字面音乐根放行任意路径", root)
		}
	}
	if runtime.GOOS == "windows" {
		return
	}
	dir := t.TempDir()
	link := filepath.Join(dir, "root-link")
	if err := os.Symlink("/", link); err != nil {
		t.Skipf("当前系统不允许创建软链: %v", err)
	}
	t.Cleanup(func() { _ = os.Remove(link) })
	if SafeInside(file, []string{link}) {
		t.Fatal("指向文件系统根的软链音乐根必须在 SafeInside 中被过滤")
	}
}

func TestSafeInsideGuard(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	sibling := root + "-evil"

	if err := os.MkdirAll(filepath.Join(root, "album", "disc1"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "album", "disc1", "song.mp3"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(sibling, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sibling, "song.mp3"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	outsideFile := filepath.Join(outside, "song.mp3")
	if err := os.WriteFile(outsideFile, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	inRoot := filepath.Join(root, "album", "disc1", "song.mp3")
	newLrc := filepath.Join(root, "album", "disc1", "song.lrc") // 尚不存在，靠父目录解析
	// 手动入库/整理落位的目标目录往往还没建：整段父目录都不存在也必须判为库内。
	newAlbum := filepath.Join(root, "新专辑", "cd1", "song.flac")
	outsideNew := filepath.Join(outside, "新专辑", "song.flac")
	cases := []struct {
		name string
		path string
		want bool
	}{
		{"目录本身", root, true},
		{"根内文件", inRoot, true},
		{"根内新建文件", newLrc, true},
		{"根内新建目录下的文件", newAlbum, true},
		{"根外新建目录下的文件", outsideNew, false},
		{"根外文件", outsideFile, false},
		{"前缀相同的兄弟目录", filepath.Join(sibling, "song.mp3"), false},
		{"相对路径越界", filepath.Join(root, "..", filepath.Base(outside), "song.mp3"), false},
		{"空路径", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := SafeInside(tc.path, []string{root}); got != tc.want {
				t.Fatalf("SafeInside(%q) = %v, want %v", tc.path, got, tc.want)
			}
		})
	}

	t.Run("未配置音乐目录", func(t *testing.T) {
		if SafeInside(inRoot, nil) {
			t.Fatal("没有音乐目录时不应放行")
		}
	})

	t.Run("目录外软链", func(t *testing.T) {
		link := filepath.Join(root, "escape")
		if err := os.Symlink(outside, link); err != nil {
			t.Skipf("当前系统不允许创建软链: %v", err)
		}
		if SafeInside(filepath.Join(link, "song.mp3"), []string{root}) {
			t.Fatal("指向音乐目录外的软链必须拒绝")
		}
	})

	t.Run("目录内软链", func(t *testing.T) {
		insideDir := filepath.Join(root, "album", "disc1")
		link := filepath.Join(root, "alias")
		if err := os.Symlink(insideDir, link); err != nil {
			t.Skipf("当前系统不允许创建软链: %v", err)
		}
		if !SafeInside(filepath.Join(link, "song.mp3"), []string{root}) {
			t.Fatal("指向音乐目录内的软链应放行")
		}
	})

	// 软链存在但目标已被删除：EvalSymlinks 报 ErrNotExist，不能当成普通目录放行。
	t.Run("悬空软链失败关闭", func(t *testing.T) {
		gone := filepath.Join(outside, "gone")
		if err := os.MkdirAll(gone, 0o755); err != nil {
			t.Fatal(err)
		}
		link := filepath.Join(root, "dangling")
		if err := os.Symlink(gone, link); err != nil {
			t.Skipf("当前系统不允许创建软链: %v", err)
		}
		if err := os.RemoveAll(gone); err != nil {
			t.Fatal(err)
		}
		if SafeInside(filepath.Join(link, "song.mp3"), []string{root}) {
			t.Fatal("软链存在但目标已不在时必须拒绝，不能当新路径放行")
		}
	})

	// 解析失败（软链成环）不等于「路径不存在」：不能当成普通目录拼回库内放行。
	t.Run("成环软链失败关闭", func(t *testing.T) {
		a := filepath.Join(root, "loop_a")
		b := filepath.Join(root, "loop_b")
		if err := os.Symlink(b, a); err != nil {
			t.Skipf("当前系统不允许创建软链: %v", err)
		}
		if err := os.Symlink(a, b); err != nil {
			t.Skipf("当前系统不允许创建软链: %v", err)
		}
		if SafeInside(filepath.Join(a, "song.mp3"), []string{root}) {
			t.Fatal("软链解析失败时必须拒绝，不能当普通路径放行")
		}
	})
}

func TestSafeInsideLoose(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	sibling := root + "-evil"
	if err := os.MkdirAll(filepath.Join(root, "album"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "album", "song.mp3"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(sibling, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sibling, "song.mp3"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "song.mp3"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	inRoot := filepath.Join(root, "album", "song.mp3")
	// 纯字面判断：库内放行、库外与兄弟前缀拒绝。不依赖软链，任何环境都应执行。
	if !SafeInsideLoose(inRoot, []string{root}) {
		t.Fatal("根内文件 loose 应放行")
	}
	if SafeInsideLoose(filepath.Join(root, "..", filepath.Base(outside), "song.mp3"), []string{root}) {
		t.Fatal("字面越界路径 loose 也必须拒绝")
	}
	if SafeInsideLoose(filepath.Join(sibling, "song.mp3"), []string{root}) {
		t.Fatal("前缀相同的兄弟目录 loose 必须拒绝")
	}
	if SafeInsideLoose("", []string{root}) {
		t.Fatal("空路径不放行")
	}
	if SafeInsideLoose(inRoot, nil) {
		t.Fatal("未配置目录不放行")
	}

	t.Run("跨卷软链兜底", func(t *testing.T) {
		link := filepath.Join(root, "pool-album")
		if err := os.Symlink(outside, link); err != nil {
			t.Skipf("当前系统不允许创建软链: %v", err)
		}
		linkFile := filepath.Join(link, "song.mp3")
		// 严格只按真实路径判断：目标在库外时规则为库外。
		if SafeInside(linkFile, []string{root}) {
			t.Fatal("跨卷软链严格口径应判库外")
		}
		// 默认没有授权白名单：即使逻辑路径在库内，也不得跟随到未授权库外目录。
		if SafeInsideLoose(linkFile, []string{root}) {
			t.Fatal("未授权的库内目录软链不得放行")
		}
		if SafeInsideLoose(link, []string{root}) {
			t.Fatal("未授权的目录软链本身也不得放行")
		}
		// 管理员显式把软链目标目录加入 allowed_symlink_dirs 后，才恢复支持软链专辑。
		setAllowedSymlinkTargets([]string{outside})
		t.Cleanup(func() { setAllowedSymlinkTargets(nil) })
		if !SafeInsideLoose(linkFile, []string{root}) {
			t.Fatal("已授权目标目录内的软链专辑应按逻辑路径兜底放行")
		}
		if !SafeInsideLoose(link, []string{root}) {
			t.Fatal("末级是目录软链的库内专辑目录本身仍应放行")
		}
		// 白名单只授权指定目录：指向其他目录的软链仍拒绝。
		other := t.TempDir()
		otherLink := filepath.Join(root, "other-album")
		if err := os.Symlink(other, otherLink); err != nil {
			t.Skipf("当前系统不允许创建软链: %v", err)
		}
		if SafeInsideLoose(filepath.Join(otherLink, "song.mp3"), []string{root}) {
			t.Fatal("白名单外的目标目录不得借库内软链放行")
		}

		// 库外软链（逻辑路径本身就在根外）：loose 不得兜底放行。
		// 链接指向另一个根外目录，真实目标与逻辑路径都不在配置根内，严格口径与
		// 字面兜底都必须拒绝；不能把链接指向 root，否则解析后落在根内、严格口径本就放行。
		secretDir := t.TempDir()
		outLink := filepath.Join(outside, "escape")
		if err := os.Symlink(secretDir, outLink); err != nil {
			t.Skipf("当前系统不允许创建软链: %v", err)
		}
		if SafeInsideLoose(filepath.Join(outLink, "song.mp3"), []string{root}) {
			t.Fatal("库外路径经软链不得被 loose 放行")
		}
	})

	t.Run("末级文件软链拒绝", func(t *testing.T) {
		link := filepath.Join(root, "escape.mp3")
		t.Cleanup(func() { _ = os.Remove(link) })
		if err := os.Symlink(filepath.Join(outside, "song.mp3"), link); err != nil {
			t.Skipf("当前系统不允许创建软链: %v", err)
		}
		if SafeInsideLoose(link, []string{root}) {
			t.Fatal("逻辑路径在库内、但末级是指向库外文件的软链必须拒绝")
		}
		// 即使目标本身在库内，末级文件软链也不是受支持的曲目形态（扫描会跳过它）。
		insideLink := filepath.Join(root, "alias.mp3")
		t.Cleanup(func() { _ = os.Remove(insideLink) })
		if err := os.Symlink(inRoot, insideLink); err != nil {
			t.Skipf("当前系统不允许创建软链: %v", err)
		}
		if SafeInsideLoose(insideLink, []string{root}) {
			t.Fatal("末级文件软链应统一拒绝，而不是跟随到目标文件")
		}
	})
}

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

func TestIsPathAbsentError(t *testing.T) {
	if !IsPathAbsentError(&os.PathError{Op: "lstat", Path: "x", Err: syscall.ENOTDIR}) {
		t.Fatal("POSIX 下父路径为普通文件的 ENOTDIR 应按末级不存在处理")
	}
	if !IsPathAbsentError(&os.PathError{Op: "lstat", Path: "x", Err: os.ErrNotExist}) {
		t.Fatal("ENOENT 应按末级不存在处理")
	}
	if IsPathAbsentError(&os.PathError{Op: "lstat", Path: "x", Err: os.ErrPermission}) {
		t.Fatal("权限错误必须保持失败关闭，不能被当成路径不存在")
	}
}

func TestSafeInsideLooseParentPathIsFile(t *testing.T) {
	root := t.TempDir()
	blocker := filepath.Join(root, "占位.mp3")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	// 父级被普通文件占住时末级必然不存在；Linux 返回 ENOTDIR、Windows 返回
	// ERROR_PATH_NOT_FOUND，两个平台都应在 loose 入口按“末级不存在”放行，
	// 再由后续具体操作报告文件/目录错误。
	if !SafeInsideLoose(filepath.Join(blocker, "song.lrc"), []string{root}) {
		t.Fatal("父路径为普通文件的末级不存在路径不应被判成库外")
	}
}

func TestPathBlocksFallback(t *testing.T) {
	dir := t.TempDir()
	if pathBlocksFallback(dir) {
		t.Fatal("普通目录不应阻止回退")
	}
	if pathBlocksFallback(filepath.Join(dir, "missing")) {
		t.Fatal("确实不存在的路径不应阻止回退")
	}
	link := filepath.Join(dir, "link")
	// 先注册清理再建链：某些 Windows 环境下 os.Symlink 会建出链接却仍返回
	// 错误，测试随后 Skip；不提前清理的话成环链接会让 t.TempDir 的 RemoveAll
	// 无限递归。
	t.Cleanup(func() { _ = os.Remove(link) })
	if err := os.Symlink(dir, link); err != nil {
		t.Skipf("当前系统不允许创建软链: %v", err)
	}
	if !pathBlocksFallback(link) {
		t.Fatal("软链存在时必须阻止回退")
	}
}

// sameFilePath 按文件身份比较两个路径。
// Windows 的 EvalSymlinks 会把 8.3 短名（RUNNER~1）展开成长名（runneradmin），
// 两者其实是同一个目录；其它系统上等价于字符串相等。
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

func TestResolveWalkRoot(t *testing.T) {
	dir := t.TempDir()
	got, err := ResolveWalkRoot(dir)
	if err != nil || (got != filepath.Clean(dir) && !(runtime.GOOS == "windows" && sameFilePath(got, dir))) {
		t.Fatalf("普通目录应原样返回（Windows 上允许 8.3 短名展开成长名）：got %s err %v", got, err)
	}

	broken := filepath.Join(dir, "broken-link")
	if err := os.Symlink(filepath.Join(dir, "missing"), broken); err != nil {
		t.Skipf("当前系统不允许创建软链: %v", err)
	}
	if _, err := ResolveWalkRoot(broken); err == nil {
		t.Fatal("断链根必须返回错误，不能退回字面软链路径")
	}

	// 父目录是软链、最后一级是普通目录时，也必须解析到真实目录：
	// 否则 /link/sub 和 /real/sub 会被当成两个真实根重复扫描。
	realSub := filepath.Join(dir, "real", "sub")
	if err := os.MkdirAll(realSub, 0o755); err != nil {
		t.Fatal(err)
	}
	parentLink := filepath.Join(dir, "parent-link")
	if err := os.Symlink(filepath.Join(dir, "real"), parentLink); err != nil {
		t.Skipf("当前系统不允许创建软链: %v", err)
	}
	got, err = ResolveWalkRoot(filepath.Join(parentLink, "sub"))
	if err != nil || (got != realSub && !sameFilePath(got, realSub)) {
		t.Fatalf("父目录软链应解析到 %s：got %s err %v", realSub, got, err)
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
	return filepath.Join(abs, "internal", "store", "safe_path.go")
}

// 白名单目录本身是指向 / 的软链时，解析后等于放开整个文件系统，必须拒绝。
func TestAllowedSymlinkRootRejectsFilesystemRootLink(t *testing.T) {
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
	setAllowedSymlinkTargets([]string{link})
	if roots := AllowedSymlinkRoots(); len(roots) != 0 {
		t.Fatalf("指向文件系统根的白名单项不得生效，实际 %v", roots)
	}
	if symlinkTargetAllowed(link) {
		t.Fatal("指向文件系统根的白名单不能放行任意软链目标")
	}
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
