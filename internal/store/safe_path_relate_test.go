package store

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRelateBasicBounds(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "Album", "Disc1"), 0o755); err != nil {
		t.Fatal(err)
	}
	song := filepath.Join(root, "Album", "Disc1", "song.flac")
	if err := os.WriteFile(song, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	outsideSong := filepath.Join(outside, "song.flac")
	if err := os.WriteFile(outsideSong, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		path string
		root string
		want PathRelation
	}{
		{"根自身", root, root, PathSame},
		{"根内文件", song, root, PathInside},
		{"根内尚不存在叶子", filepath.Join(root, "新专辑", "cd1", "song.lrc"), root, PathInside},
		{"根外文件", outsideSong, root, PathOutside},
		{"兄弟前缀目录", filepath.Join(root+"-evil", "song.flac"), root, PathOutside},
		{"路径穿越到库外", filepath.Join(root, "Album", "..", "..", filepath.Base(outside), "song.flac"), root, PathOutside},
		{"路径穿越后仍在库内", filepath.Join(root, "Album", "..", "..", filepath.Base(root), "Album", "Disc1", "song.flac"), root, PathInside},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Relate(tc.path, tc.root); got != tc.want {
				t.Fatalf("Relate(%q, %q) = %v, want %v", tc.path, tc.root, got, tc.want)
			}
			if got := RelateLexical(tc.path, tc.root); got != tc.want {
				t.Fatalf("RelateLexical(%q, %q) = %v, want %v", tc.path, tc.root, got, tc.want)
			}
		})
	}
}

// 大小写变体：在大小写不敏感/可折叠文件系统上必须识别为同一目录；
// 在 ext4 这类大小写敏感文件系统上，两个真实不同目录不能被误判为同一个。
func TestRelateCaseVariantBoundary(t *testing.T) {
	root := t.TempDir()
	upper := filepath.Join(root, "Album")
	lower := filepath.Join(root, "album")
	if err := os.MkdirAll(upper, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(lower, 0o755); err != nil {
		t.Fatal(err)
	}
	alias := sameFilePath(upper, lower)
	aliasSong := filepath.Join(lower, "song.flac")
	wantInside := PathOutside
	wantSame := PathOutside
	if alias {
		wantInside = PathInside
		wantSame = PathSame
	}
	if got := Relate(aliasSong, upper); got != wantInside {
		t.Fatalf("Relate 大小写变体 = %v, want %v (alias=%v)", got, wantInside, alias)
	}
	if got := RelateLexical(aliasSong, upper); got != wantInside {
		t.Fatalf("RelateLexical 大小写变体 = %v, want %v (alias=%v)", got, wantInside, alias)
	}
	if got := Relate(lower, upper); got != wantSame {
		t.Fatalf("Relate 目录本身大小写变体 = %v, want %v (alias=%v)", got, wantSame, alias)
	}
	if got := RelateLexical(lower, upper); got != wantSame {
		t.Fatalf("RelateLexical 目录本身大小写变体 = %v, want %v (alias=%v)", got, wantSame, alias)
	}
}

// macOS 等 NFC/NFD 归一化文件系统上同一目录的不同 Unicode 写法应判为同一目录；
// 其他系统上两个真实不同目录仍应区分。
func TestRelateUnicodeNormalizationBoundary(t *testing.T) {
	root := t.TempDir()
	nfc := filepath.Join(root, "caf\u00e9")
	nfd := filepath.Join(root, "cafe\u0301")
	if err := os.MkdirAll(nfc, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(nfd, 0o755); err != nil {
		t.Fatal(err)
	}
	alias := sameFilePath(nfc, nfd)
	wantInside := PathOutside
	if alias {
		wantInside = PathInside
	}
	if got := Relate(filepath.Join(nfd, "song.flac"), nfc); got != wantInside {
		t.Fatalf("Relate NFC/NFD = %v, want %v (alias=%v)", got, wantInside, alias)
	}
	if got := RelateLexical(filepath.Join(nfd, "song.flac"), nfc); got != wantInside {
		t.Fatalf("RelateLexical NFC/NFD = %v, want %v (alias=%v)", got, wantInside, alias)
	}
}

func TestRelateSymlinkSemantics(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	insideDir := filepath.Join(root, "album")
	if err := os.MkdirAll(insideDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(insideDir, "song.mp3"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "song.mp3"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	insideLink := filepath.Join(root, "inside-link")
	if err := os.Symlink(insideDir, insideLink); err != nil {
		t.Skipf("当前系统不允许创建软链: %v", err)
	}
	escapeLink := filepath.Join(root, "escape-link")
	if err := os.Symlink(outside, escapeLink); err != nil {
		t.Skipf("当前系统不允许创建软链: %v", err)
	}
	if got := RelateLexical(filepath.Join(insideLink, "song.mp3"), root); got != PathInside {
		t.Fatalf("库内软链逻辑路径 RelateLexical = %v, want inside", got)
	}
	if got := Relate(filepath.Join(insideLink, "song.mp3"), root); got != PathInside {
		t.Fatalf("库内软链 Relate = %v, want inside", got)
	}
	if got := Relate(filepath.Join(escapeLink, "song.mp3"), root); got != PathOutside {
		t.Fatalf("库外软链 Relate = %v, want outside", got)
	}
	if got := RelateLexical(filepath.Join(escapeLink, "song.mp3"), root); got != PathInside {
		t.Fatalf("RelateLexical 不应解析软链，得到 %v", got)
	}

	// O-8 观察项：RelateLexical 虽然不做 resolveForCheck，但祖先身份兜底仍会
	// os.Stat 跟随软链，因此指向音乐根外部软链别名会被判为库内（物理目标确实在库内）。
	aliasRoot := filepath.Join(filepath.Dir(root), "root-alias")
	if err := os.Symlink(root, aliasRoot); err != nil {
		t.Skipf("当前系统不允许创建软链: %v", err)
	}
	aliasedSong := filepath.Join(aliasRoot, "album", "song.mp3")
	if got := RelateLexical(aliasedSong, root); got != PathInside {
		t.Fatalf("根软链别名的 RelateLexical 祖先兜底 = %v, want inside", got)
	}
	if got := Relate(aliasedSong, root); got != PathInside {
		t.Fatalf("根软链别名的 Relate = %v, want inside", got)
	}
	if SafeInside(filepath.Join(escapeLink, "song.mp3"), []string{root}) {
		t.Fatal("SafeInside 必须拒绝库外软链")
	}
	if !literalInside(filepath.Join(escapeLink, "song.mp3"), []string{root}) {
		t.Fatal("literalInside 只认字面路径，应判库内")
	}
	if !literalInside(filepath.Join(insideLink, "song.mp3"), []string{root}) {
		t.Fatal("literalInside 应允许库内逻辑路径")
	}
}

// O-8 观察项：Relate/RelateLexical 用 filepath.Abs 补全相对路径，相对一侧会按
// 进程当前工作目录解析。服务恰好在音乐根内启动时，相对路径会被判为库内。
func TestRelateRelativePathResolvesAgainstWorkingDirectory(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "album"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(root)
	relSong := filepath.Join("album", "song.flac")
	if got := RelateLexical(relSong, root); got != PathInside {
		t.Fatalf("CWD 在音乐根内时相对路径 RelateLexical = %v, want inside", got)
	}
	if got := Relate(relSong, root); got != PathInside {
		t.Fatalf("CWD 在音乐根内时相对路径 Relate = %v, want inside", got)
	}
	if got := RelateLexical(relSong, "."); got != PathInside {
		t.Fatalf("相对根路径按 CWD 解析 = %v, want inside", got)
	}
}

func TestRelateUnknownFailClosed(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	// 软链成环导致解析失败，必须返回 Unknown，由调用方失败关闭。
	a := filepath.Join(root, "loop-a")
	b := filepath.Join(root, "loop-b")
	if err := os.Symlink(b, a); err != nil {
		t.Skipf("当前系统不允许创建软链: %v", err)
	}
	if err := os.Symlink(a, b); err != nil {
		t.Fatal(err)
	}
	if got := Relate(filepath.Join(a, "song.mp3"), root); got != PathUnknown {
		t.Fatalf("成环软链 Relate = %v, want unknown", got)
	}
	if SafeInside(filepath.Join(a, "song.mp3"), []string{root}) {
		t.Fatal("PathUnknown 必须失败关闭")
	}

	// 权限不足无法确认目录身份时也不能放行。
	secret := filepath.Join(outside, "secret")
	if err := os.MkdirAll(filepath.Join(secret, "album"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(secret, 0); err != nil {
		t.Skipf("chmod 不支持: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(secret, 0o755) })
	if _, err := os.Stat(filepath.Join(secret, "album")); err == nil {
		t.Skip("当前用户不受目录权限限制，无法构造权限失败场景")
	}
	if got := Relate(filepath.Join(secret, "album", "song.mp3"), root); got != PathUnknown {
		t.Fatalf("权限失败 Relate = %v, want unknown", got)
	}
}

// 配置根尚未创建时，按精确路径清理得到的库内路径仍应保持原有放行行为。
func TestRelateMissingRootExactPath(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "尚未创建的音乐目录")
	path := filepath.Join(root, "album", "song.flac")
	if got := Relate(path, root); got != PathInside {
		t.Fatalf("根不存在时 Relate 精确库内路径 = %v, want inside", got)
	}
	if got := RelateLexical(path, root); got != PathInside {
		t.Fatalf("根不存在时 RelateLexical 精确库内路径 = %v, want inside", got)
	}
	if got := Relate(root+string(os.PathSeparator)+".", root); got != PathSame {
		t.Fatalf("带点段根路径 = %v, want same", got)
	}
}
