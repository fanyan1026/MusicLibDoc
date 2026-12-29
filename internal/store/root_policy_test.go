package store

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestClassifyRootReasons(t *testing.T) {
	root := t.TempDir()
	if st := ClassifyRoot(root); st.Class != RootReady || st.Real == "" || !ValidMusicDir(root) {
		t.Fatalf("正常目录应 ready: %+v", st)
	}
	file := filepath.Join(root, "song.mp3")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if st := ClassifyRoot(file); st.Class != RootInvalid || st.Reason != RootReasonNotDir {
		t.Fatalf("普通文件应报 not_dir: %+v", st)
	}
	missing := filepath.Join(root, "missing", "music")
	if st := ClassifyRoot(missing); st.Class != RootOffline || st.Reason != RootReasonOffline {
		t.Fatalf("不存在路径应保留为离线根: %+v", st)
	}
	if !ValidConfiguredRoot(missing) {
		t.Fatal("离线根应允许保存在配置中")
	}
	for _, p := range []string{"/", string(os.PathSeparator), "relative/music", ""} {
		if st := ClassifyRoot(p); st.Class != RootInvalid || st.Reason == RootReasonNone {
			t.Fatalf("非法根 %q 应带原因拒绝: %+v", p, st)
		}
	}
}

func TestRootPolicyCheckDecisions(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	sibling := root + "-evil"
	if err := os.MkdirAll(filepath.Join(root, "album"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(sibling, 0o755); err != nil {
		t.Fatal(err)
	}
	insideSong := filepath.Join(root, "album", "song.flac")
	outsideSong := filepath.Join(outside, "song.flac")
	siblingSong := filepath.Join(sibling, "song.flac")
	policy := NewRootPolicy([]string{root})
	cases := []struct {
		name   string
		path   string
		allow  bool
		reason PolicyReason
	}{
		{"根自身", root, true, PolicyReasonAllowed},
		{"根内文件", insideSong, true, PolicyReasonAllowed},
		{"根外文件", outsideSong, false, PolicyReasonOutside},
		{"兄弟前缀目录", siblingSong, false, PolicyReasonOutside},
		{"空路径", "", false, PolicyReasonEmptyPath},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dec := policy.CheckStrict(tc.path)
			if dec.Allow != tc.allow || dec.Reason != tc.reason {
				t.Fatalf("CheckStrict(%q) = %+v, want allow=%v reason=%q", tc.path, dec, tc.allow, tc.reason)
			}
			if got := SafeInside(tc.path, []string{root}); got != tc.allow {
				t.Fatalf("SafeInside(%q) = %v, want %v（兼容层不得漂移）", tc.path, got, tc.allow)
			}
		})
	}
	if dec := NewRootPolicy(nil).CheckStrict(insideSong); dec.Allow || dec.Reason != PolicyReasonNoRoots {
		t.Fatalf("无根策略应拒绝并说明 no_roots: %+v", dec)
	}
}

func TestRootPolicyLooseSymlinkRules(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	album := filepath.Join(root, "album")
	if err := os.MkdirAll(album, 0o755); err != nil {
		t.Fatal(err)
	}
	song := filepath.Join(album, "song.flac")
	if err := os.WriteFile(song, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	linkOutside := filepath.Join(root, "linked-album")
	if err := os.Symlink(outside, linkOutside); err != nil {
		t.Skipf("当前系统不允许创建软链: %v", err)
	}
	linkFile := filepath.Join(root, "song-link.flac")
	if err := os.Symlink(song, linkFile); err != nil {
		t.Skipf("当前系统不允许创建文件软链: %v", err)
	}
	allowed := NewRootPolicyWithSymlinks([]string{root}, []string{outside})
	if dec := allowed.CheckLoose(linkOutside); !dec.Allow || dec.Reason != PolicyReasonAllowed || dec.Target == "" {
		t.Fatalf("白名单目标应放行库内目录软链: %+v", dec)
	}
	if dec := allowed.CheckStrict(linkOutside); dec.Allow {
		t.Fatalf("严格模式不得放行库外软链: %+v", dec)
	}
	if dec := NewRootPolicy([]string{root}).CheckLoose(linkOutside); dec.Allow || dec.Reason != PolicyReasonSymlinkDenied {
		t.Fatalf("未授权目标应拒绝并报 symlink_denied: %+v", dec)
	}
	if dec := allowed.CheckLoose(linkFile); dec.Allow || dec.Reason != PolicyReasonLeafSymlink {
		t.Fatalf("末级文件软链应拒绝并报 leaf_symlink: %+v", dec)
	}
	if dec := allowed.CheckLoose(filepath.Join(root, "新专辑", "song.flac")); !dec.Allow {
		t.Fatalf("根内尚不存在的新文件应放行: %+v", dec)
	}
}

func TestRootPolicyRejectsRootReplacedByFilesystemRootSymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 下 / 不是当前卷根目录")
	}
	parent := t.TempDir()
	root := filepath.Join(parent, "music")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	outsideFile := filepath.Join(outside, "song.flac")
	if err := os.WriteFile(outsideFile, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	policy := NewRootPolicy([]string{root})
	if policy.CheckStrict(outsideFile).Allow {
		t.Fatal("库外文件不应放行")
	}
	if err := os.Remove(root); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/", root); err != nil {
		t.Skipf("当前系统不允许创建软链: %v", err)
	}
	if dec := policy.CheckStrict(outsideFile); dec.Allow {
		t.Fatalf("根快照创建后被替换为指向 / 的软链，必须继续拒绝: %+v", dec)
	}
	if dec := policy.CheckLoose(outsideFile); dec.Allow {
		t.Fatalf("宽松模式同样不得跟随被替换的根软链: %+v", dec)
	}
}

func TestRootPolicyLexicalCacheRevalidatesRoot(t *testing.T) {
	root := t.TempDir()
	song := filepath.Join(root, "song.flac")
	if err := os.WriteFile(song, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	policy := NewRootPolicy([]string{root})
	if !policy.CheckStrict(song).Allow {
		t.Fatal("根内文件应放行")
	}
	if err := os.RemoveAll(root); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(root, []byte("not a dir"), 0o600); err != nil {
		t.Fatal(err)
	}
	if policy.CheckStrict(song).Allow {
		t.Fatal("根被替换为普通文件后必须拒绝，不能复用旧的词法根缓存")
	}
	if err := os.Remove(root); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if !policy.CheckStrict(song).Allow {
		t.Fatal("根恢复为目录后应重新放行")
	}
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
	prev := loadAllowedSymlinkState()
	t.Cleanup(func() {
		allowedSymlinkTargets.Store(prev)
	})
	setAllowedSymlinkTargets(nil)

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

func BenchmarkRootPolicyCheckLoose(b *testing.B) {
	roots := make([]string, 0, 4)
	for i := 0; i < 4; i++ {
		root := b.TempDir()
		if err := os.MkdirAll(filepath.Join(root, "album"), 0o755); err != nil {
			b.Fatal(err)
		}
		roots = append(roots, root)
	}
	song := filepath.Join(roots[0], "album", "song.flac")
	if err := os.WriteFile(song, []byte("x"), 0o600); err != nil {
		b.Fatal(err)
	}
	policy := NewRootPolicy(roots)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if !policy.CheckLoose(song).Allow {
			b.Fatal("根内文件被拒绝")
		}
	}
}
