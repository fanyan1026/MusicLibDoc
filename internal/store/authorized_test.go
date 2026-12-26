package store

import (
	"os"
	"testing"
)

func TestAuthorizedPathsParsing(t *testing.T) {
	t.Setenv("TRIM_DATA_ACCESSIBLE_PATHS", "/vol1/1000/音乐:/vol2/music:,relative:/vol1/1000/影视")
	got := AuthorizedPaths()
	if len(got) != 3 {
		t.Fatalf("应保留 3 个绝对路径（丢弃空项与相对路径），实际 %v", got)
	}
	if got[0] != "/vol1/1000/音乐" || got[1] != "/vol2/music" || got[2] != "/vol1/1000/影视" {
		t.Fatalf("路径解析不符合预期：%v", got)
	}
}

func TestAuthorizedPathsEmpty(t *testing.T) {
	t.Setenv("TRIM_DATA_ACCESSIBLE_PATHS", "")
	if got := AuthorizedPaths(); len(got) != 0 {
		t.Fatalf("空变量应返回空列表，实际 %v", got)
	}
}

func TestAdoptAuthorizedPathsFillsMissingDirs(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TRIM_PKGVAR", dir)
	t.Setenv("TRIM_DATA_ACCESSIBLE_PATHS", "/vol1/music")
	InitPathsForTest()
	if n := AdoptAuthorizedPaths(); n != 1 {
		t.Fatalf("首次启动应回填 1 个目录，实际 %d", n)
	}
	got := MusicDirs(LoadConfig())
	if len(got) != 1 || got[0] != "/vol1/music" {
		t.Fatalf("回填后的音乐目录=%v", got)
	}
}

func TestAdoptAuthorizedPathsKeepsUserClearedDirs(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TRIM_PKGVAR", dir)
	t.Setenv("TRIM_DATA_ACCESSIBLE_PATHS", "/vol1/music")
	InitPathsForTest()
	if err := os.WriteFile(ConfigFile(), []byte(`{"music_dirs":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	// 直接写盘绕过缓存，模拟重启后重新读取。
	resetConfigCache()
	if n := AdoptAuthorizedPaths(); n != 0 {
		t.Fatalf("显式清空 music_dirs 后不应再回填，实际 %d", n)
	}
	if got := MusicDirs(LoadConfig()); len(got) != 0 {
		t.Fatalf("用户清空的 music_dirs 被回填：%v", got)
	}
}
