package scan

// 软链专辑目录：曲库常见做法是把一张专辑软链到另一个卷。filepath.Walk 用 Lstat
// 不跟软链，这样的目录既不是 IsDir() 也没有音频扩展名，会被静默丢掉——整库替换
// 后这些曲目算「已删除」，人工标记/核对结论/专辑匹配一起没了。

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// symlinkDirOrSkip 建「指向目录的链接」。Windows 普通用户建不了 symlink
// （需开发者模式），但目录 junction 不需要权限，Go 的 Lstat 同样把它报成
// ModeSymlink，足以覆盖 walkFollow 的分支。
func symlinkDirOrSkip(t *testing.T, target, link string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		// Windows 上不放先试 os.Symlink：失败时会留下一个半成品，junction 再建
		// 就报「已存在」。junction 不需要权限，Lstat 同样报 ModeSymlink。
		if out, jerr := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput(); jerr != nil {
			t.Skipf("本机不能建目录 junction：%v\n%s", jerr, out)
		}
		// 成环 junction 必须在 t.TempDir 清理前先摘掉：Go 1.27 的 Windows
		// RemoveAll 会沿 junction 递归，留下死循环导致整个包测试超时。
		t.Cleanup(func() { _ = os.Remove(link) })
		return
	}
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("本机不能建软链：%v", err)
	}
	t.Cleanup(func() { _ = os.Remove(link) })
}

func TestIterFilesFollowsSymlinkedDir(t *testing.T) {
	root := t.TempDir()
	pool := t.TempDir() // 另一个卷上的真实目录
	if err := os.MkdirAll(filepath.Join(pool, "album"), 0o755); err != nil {
		t.Fatal(err)
	}
	song := filepath.Join(pool, "album", "song.flac")
	if err := os.WriteFile(song, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "歌手", "叶惠美")
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	symlinkDirOrSkip(t, filepath.Join(pool, "album"), link)
	store.SetAllowedSymlinkTargetsForTest([]string{pool})
	t.Cleanup(func() { store.SetAllowedSymlinkTargetsForTest(nil) })

	files, skipped, err := iterFiles(root, true, nil, nil)
	if err != nil {
		t.Fatalf("遍历失败：%v", err)
	}
	if len(skipped) != 0 {
		t.Fatalf("软链目录不该被当成读不了的目录：%+v", skipped)
	}
	if len(files) != 1 || filepath.Base(files[0]) != "song.flac" {
		t.Fatalf("软链目录里的曲目必须被扫到，实际 %v", files)
	}
	// 路径要落在软链本身之下（后续曲目主键按扫描路径算，与旧记录才对得上）
	if filepath.Base(filepath.Dir(files[0])) != "叶惠美" {
		t.Fatalf("应以软链路径报出曲目，实际 %q", files[0])
	}
}

// 未在 allowed_symlink_dirs 里的库外目录软链必须整棵跳过：不能读目录、不能索引曲目，
// 也不能在跟进前清理目标里名称匹配事务留底规则的旧隐藏文件。
func TestIterFilesSkipsUnauthorizedSymlinkDir(t *testing.T) {
	store.SetAllowedSymlinkTargetsForTest(nil)
	t.Cleanup(func() { store.SetAllowedSymlinkTargetsForTest(nil) })
	root := t.TempDir()
	pool := t.TempDir()
	album := filepath.Join(pool, "album")
	if err := os.MkdirAll(album, 0o755); err != nil {
		t.Fatal(err)
	}
	song := filepath.Join(album, "song.flac")
	if err := os.WriteFile(song, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	stage := filepath.Join(album, ".song.lrc.mltx-0123456789ab")
	if err := os.WriteFile(stage, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(stage, past, past); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "evil")
	symlinkDirOrSkip(t, album, link)

	files, skipped, err := iterFiles(root, true, nil, nil)
	if err != nil {
		t.Fatalf("遍历失败：%v", err)
	}
	if len(files) != 0 {
		t.Fatalf("未授权软链目录中的曲目不能入库，实际 %v", files)
	}
	if len(skipped) != 1 || filepath.Clean(skipped[0].path) != filepath.Clean(link) || !skipped[0].benign || !strings.Contains(skipped[0].err, "not allowed") {
		t.Fatalf("未授权软链目录应 benign 跳过并说明原因，实际 %+v", skipped)
	}
	if _, err := os.Stat(stage); err != nil {
		t.Fatalf("未授权软链目标里的留底文件绝不能被清理：%v", err)
	}
}

// 旧配置/手改配置里指向文件系统根的软链音乐根不能进入遍历，必须按坏根记下，
// 否则扫描会把整盘当成音乐库。
func TestCollectRootRejectsSymlinkToFilesystemRoot(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("不在 Windows 临时目录创建指向盘根的链接，避免清理阶段沿链接遍历整盘")
	}
	root := t.TempDir()
	link := filepath.Join(root, "root-link")
	if err := os.Symlink(string(os.PathSeparator), link); err != nil {
		t.Skipf("本机不能建软链：%v", err)
	}
	t.Cleanup(func() { _ = os.Remove(link) })

	w := newWalker(Config{}, nil)
	rw := w.collectRoot(link, []string{link}, true, nil, map[string]bool{})
	if !rw.bad {
		t.Fatal("指向文件系统根的音乐根必须按坏根处理")
	}
	if len(rw.audio) != 0 || len(rw.lrc) != 0 {
		t.Fatalf("坏根不应产出任何曲目/歌词，实际 audio=%d lrc=%d", len(rw.audio), len(rw.lrc))
	}
}

// 隐藏目录别名被 SkipDir 跳过后，不能占用真实目录的文件标识导致另一个合法
// 别名也被判重复跳过，否则整张专辑会从扫描结果里消失。
func TestIterFilesSkippedAliasDoesNotBlockRealDir(t *testing.T) {
	root := t.TempDir()
	pool := t.TempDir()
	album := filepath.Join(pool, "album")
	if err := os.MkdirAll(album, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(album, "song.flac"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	symlinkDirOrSkip(t, album, filepath.Join(root, ".hidden-link"))
	symlinkDirOrSkip(t, album, filepath.Join(root, "album-link"))
	store.SetAllowedSymlinkTargetsForTest([]string{pool})
	t.Cleanup(func() { store.SetAllowedSymlinkTargetsForTest(nil) })

	files, _, err := iterFiles(root, true, nil, nil)
	if err != nil {
		t.Fatalf("遍历失败：%v", err)
	}
	if len(files) != 1 || filepath.Base(filepath.Dir(files[0])) != "album-link" {
		t.Fatalf("隐藏别名不应阻塞合法别名的目录进入，实际 %v", files)
	}
}

func TestIterFilesSymlinkLoopDoesNotRecurse(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "a"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "a", "x.mp3"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	symlinkDirOrSkip(t, root, filepath.Join(root, "a", "loop"))

	files, _, err := iterFiles(root, true, nil, nil)
	if err != nil {
		t.Fatalf("成环软链必须安全返回，实际 %v", err)
	}
	if len(files) != 1 {
		t.Fatalf("成环软链不该重复扫出文件，实际 %v", files)
	}
}

func TestIterFilesDuplicateRealDirReportsSkipped(t *testing.T) {
	root := t.TempDir()
	realDir := filepath.Join(root, "Album")
	if err := os.MkdirAll(realDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(realDir, "song.mp3"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	// 别名按字典序先于真实目录被遍历：真实目录随后命中 SameFile 去重。
	symlinkDirOrSkip(t, realDir, filepath.Join(root, "00-album-link"))

	files, skipped, err := iterFiles(root, true, nil, nil)
	if err != nil {
		t.Fatalf("遍历失败：%v", err)
	}
	if len(files) != 1 {
		t.Fatalf("同一真实目录只应扫出一份文件，实际 %v", files)
	}
	want := filepath.Clean(realDir)
	found := false
	for _, sk := range skipped {
		if filepath.Clean(sk.path) == want {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("被去重跳过的真实目录必须进 skipped 保住旧记录，实际 skipped=%+v", skipped)
	}
}

func TestIterFilesBrokenSymlinkGoesToSkipped(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 普通用户建不了断链（junction 不能指向不存在的目标）")
	}
	root := t.TempDir()
	link := filepath.Join(root, "broken")
	if err := os.Symlink(filepath.Join(root, "nope"), link); err != nil {
		t.Skipf("本机不能建软链：%v", err)
	}

	_, skipped, err := iterFiles(root, true, nil, nil)
	if err != nil {
		t.Fatalf("断链不该让整棵树失败：%v", err)
	}
	if len(skipped) != 1 || filepath.Clean(skipped[0].path) != filepath.Clean(link) {
		t.Fatalf("断链必须记进 SkippedDirs（否则其下旧记录会被当删除），实际 %+v", skipped)
	}
	if skipped[0].benign {
		t.Fatal("断链是读取失败，不能标成 benign（否则会误判扫描完整）")
	}
}

// 指向文件的软链不入库：只保留「软链目录」这一种受支持形态，避免库内文件软链
// 成为跟随读取根外文件的入口（ACL 只能查到逻辑路径）。跳过必须登记 skipped，
// 合并阶段 PreserveSkippedRecords 据此保住旧记录，不能把曲目连同标记/歌词删掉。
func TestIterFilesSkipsFileSymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 普通用户建不了文件软链")
	}
	root := t.TempDir()
	pool := t.TempDir()
	secret := filepath.Join(pool, "secret.flac")
	if err := os.WriteFile(secret, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "evil.flac")
	if err := os.Symlink(secret, link); err != nil {
		t.Skipf("本机不能建软链：%v", err)
	}

	files, skipped, err := iterFiles(root, true, nil, nil)
	if err != nil {
		t.Fatalf("遍历失败：%v", err)
	}
	if len(files) != 0 {
		t.Fatalf("指向文件的软链不应入库，实际 %v", files)
	}
	if len(skipped) != 1 || filepath.Clean(skipped[0].path) != filepath.Clean(link) {
		t.Fatalf("文件软链必须记进 skipped（合并时据此保留旧记录），实际 %+v", skipped)
	}
	if !skipped[0].benign {
		t.Fatal("文件软链是设计上不入库的跳过，不应把扫描判成不完整")
	}
}

// 隐藏软链名（.secret.flac）指向正常音频：按链接名判断隐藏，不能用目标名绕过。
func TestIterFilesSkipsHiddenSymlinkName(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 普通用户建不了文件软链")
	}
	root := t.TempDir()
	pool := t.TempDir()
	real := filepath.Join(pool, "song.flac")
	if err := os.WriteFile(real, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, ".secret.flac")
	if err := os.Symlink(real, link); err != nil {
		t.Skipf("本机不能建软链：%v", err)
	}

	files, _, err := iterFiles(root, true, nil, nil)
	if err != nil {
		t.Fatalf("遍历失败：%v", err)
	}
	if len(files) != 0 {
		t.Fatalf("隐藏软链名不应入库，实际 %v", files)
	}
}
