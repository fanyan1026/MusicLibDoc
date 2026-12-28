package fswalk

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func mustMkdir(t *testing.T, p string) {
	t.Helper()
	if err := os.MkdirAll(p, 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestWalkVisitsDirsAndReadEntries(t *testing.T) {
	root := t.TempDir()
	mustMkdir(t, filepath.Join(root, "b", "c"))
	mustMkdir(t, filepath.Join(root, "a"))
	mustMkdir(t, filepath.Join(root, ".hidden"))
	mustMkdir(t, filepath.Join(root, "skipme"))
	if err := os.WriteFile(filepath.Join(root, "song.flac"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	var visited, read []string
	err := Walk(root, Options{
		SkipName: func(name string, _ bool) bool {
			return name == ".hidden" || name == "skipme"
		},
		OnDir: func(e Entry) error {
			visited = append(visited, e.Path)
			return nil
		},
		OnDirRead: func(e Entry, entries []os.DirEntry) error {
			read = append(read, e.Path)
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	wantVisited := []string{root, filepath.Join(root, "a"), filepath.Join(root, "b"), filepath.Join(root, "b", "c")}
	if !reflect.DeepEqual(visited, wantVisited) {
		t.Fatalf("访问顺序不符：got=%v want=%v", visited, wantVisited)
	}
	if !reflect.DeepEqual(read, visited) {
		t.Fatalf("OnDirRead 应与 OnDir 对应：got=%v want=%v", read, visited)
	}
}

func TestWalkSkipDirSkipsSubtree(t *testing.T) {
	root := t.TempDir()
	sub := filepath.Join(root, "sub")
	mustMkdir(t, filepath.Join(sub, "nested"))
	var read []string
	err := Walk(root, Options{
		OnDir: func(e Entry) error {
			if filepath.Clean(e.Path) == filepath.Clean(sub) {
				return fs.SkipDir
			}
			return nil
		},
		OnDirRead: func(e Entry, _ []os.DirEntry) error {
			read = append(read, e.Path)
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(read) != 1 || filepath.Clean(read[0]) != filepath.Clean(root) {
		t.Fatalf("SkipDir 后不应读取子目录：%v", read)
	}
}

func TestWalkFollowsAllowedDirLinkAndDeduplicates(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	mustMkdir(t, filepath.Join(outside, "album"))
	link := filepath.Join(root, "linked-album")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("当前系统不允许创建软链: %v", err)
	}
	var visited, dups []string
	opts := Options{
		FollowDirLinks: true,
		LinkAllowed:    func(string) bool { return true },
		OnDir: func(e Entry) error {
			visited = append(visited, filepath.Clean(e.Path))
			return nil
		},
		OnDuplicate: func(e Entry) error { dups = append(dups, filepath.Clean(e.Path)); return nil },
	}
	if err := Walk(root, opts); err != nil {
		t.Fatal(err)
	}
	// 同一真实目录再挂一个别名，第二次进入必须按文件标识判重。
	second := filepath.Join(root, "second-alias")
	if err := os.Symlink(outside, second); err != nil {
		t.Skipf("当前系统不允许创建第二条软链: %v", err)
	}
	visited, dups = nil, nil
	if err := Walk(root, opts); err != nil {
		t.Fatal(err)
	}
	wantLink := filepath.Join(filepath.Clean(root), "linked-album")
	if !contains(visited, wantLink) {
		t.Fatalf("授权目录软链应被跟进：%v", visited)
	}
	if !contains(dups, filepath.Join(filepath.Clean(root), "second-alias")) {
		t.Fatalf("重复目录别名应触发 OnDuplicate：visited=%v dups=%v", visited, dups)
	}
	if !contains(visited, filepath.Join(wantLink, "album")) {
		t.Fatalf("目录软链下的真实子目录应访问一次：%v", visited)
	}
}

func contains(list []string, target string) bool {
	for _, s := range list {
		if s == filepath.Clean(target) {
			return true
		}
	}
	return false
}

func TestWalkDeniedDirLinkIsSkippedSilently(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	mustMkdir(t, filepath.Join(outside, "album"))
	link := filepath.Join(root, "linked")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("当前系统不允许创建软链: %v", err)
	}
	var visited []string
	var errs []error
	err := Walk(root, Options{
		FollowDirLinks: true,
		LinkAllowed:    func(string) bool { return false },
		OnDir: func(e Entry) error {
			visited = append(visited, filepath.Clean(e.Path))
			return nil
		},
		OnError: func(_ Entry, err error) error {
			errs = append(errs, err)
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(visited) != 1 || len(errs) != 0 {
		t.Fatalf("未授权目录软链应静默跳过：visited=%v errs=%v", visited, errs)
	}
}

func TestWalkBrokenLinkReportsError(t *testing.T) {
	root := t.TempDir()
	link := filepath.Join(root, "broken")
	if err := os.Symlink(filepath.Join(root, "missing"), link); err != nil {
		t.Skipf("当前系统不允许创建软链: %v", err)
	}
	var got Entry
	var gotErr error
	err := Walk(root, Options{
		FollowDirLinks: true,
		LinkAllowed:    func(string) bool { return true },
		OnError: func(e Entry, err error) error {
			got, gotErr = e, err
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if gotErr == nil || got.Kind != KindBrokenLink || filepath.Clean(got.Path) != filepath.Clean(link) {
		t.Fatalf("断链应上报 KindBrokenLink：entry=%+v err=%v", got, gotErr)
	}
}

func TestWalkFilesAndResolvedSkipEntry(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "song.flac")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	link := filepath.Join(root, ".hidden-link")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("当前系统不允许创建软链: %v", err)
	}
	allowed := 0
	var files []string
	var err error = Walk(root, Options{
		FollowDirLinks: true,
		LinkAllowed: func(string) bool {
			allowed++
			return true
		},
		SkipEntry: func(e Entry) bool {
			return e.IsDir() && filepath.Base(e.Path) == ".hidden-link"
		},
		OnFile: func(e Entry) error {
			if e.Info == nil || e.Kind != KindFile {
				t.Fatalf("普通文件应带 Lstat 信息：%+v", e)
			}
			files = append(files, filepath.Clean(e.Path))
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 || files[0] != filepath.Clean(file) {
		t.Fatalf("普通文件应回调一次：%v", files)
	}
	if allowed != 0 {
		t.Fatalf("SkipEntry 跳过的隐藏目录软链不应再走 LinkAllowed：%d", allowed)
	}
}

func TestWalkOnLinkDeniedCallback(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	link := filepath.Join(root, "linked")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("当前系统不允许创建软链: %v", err)
	}
	var denied []string
	err := Walk(root, Options{
		FollowDirLinks: true,
		LinkAllowed:    func(string) bool { return false },
		OnLinkDenied: func(e Entry) error {
			denied = append(denied, filepath.Clean(e.Path))
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(denied) != 1 || denied[0] != filepath.Clean(link) {
		t.Fatalf("被拒绝的目录软链应回调 OnLinkDenied：%v", denied)
	}
}

func TestWalkOnErrorCanAbortAndStopEndsCleanly(t *testing.T) {
	root := t.TempDir()
	missing := filepath.Join(root, "no-such-root")
	sentinel := errors.New("stop on root error")
	err := Walk(missing, Options{
		OnError: func(_ Entry, _ error) error { return sentinel },
	})
	if !errors.Is(err, sentinel) {
		t.Fatalf("OnError 返回错误应中止 Walk：%v", err)
	}
	calls := 0
	err = Walk(root, Options{
		OnDirRead: func(_ Entry, _ []os.DirEntry) error {
			calls++
			return fs.SkipAll
		},
	})
	if err != nil || calls != 1 {
		t.Fatalf("fs.SkipAll 应无错结束：calls=%d err=%v", calls, err)
	}
	stopped := false
	calls = 0
	err = Walk(root, Options{
		Stop: func() bool { return stopped },
		OnDir: func(Entry) error {
			calls++
			stopped = true
			return nil
		},
	})
	if err != nil || calls != 1 {
		t.Fatalf("Stop 后应停止遍历：calls=%d err=%v", calls, err)
	}
}
