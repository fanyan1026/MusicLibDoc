package store

import (
	"os"
	"strings"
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

func TestAuthorizedPathsSkipsHomeRoots(t *testing.T) {
	t.Setenv("TRIM_DATA_ACCESSIBLE_PATHS", "/:/vol1:/vol1/1000:/vol1/1000/:/home/alice:/Users/alice:/vol2/music")
	got := AuthorizedPaths()
	if len(got) != 1 || got[0] != "/vol2/music" {
		t.Fatalf("根目录与用户主目录都应跳过，只保留 /vol2/music，实际 %v", got)
	}
}

func TestAuthorizedPathsLogsIgnoredBroadPaths(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	InitPathsForTest()
	t.Setenv("TRIM_DATA_ACCESSIBLE_PATHS", "/:/vol1:/vol1/1000:/home/alice:/vol2/music")
	if got := AuthorizedPaths(); len(got) != 1 || got[0] != "/vol2/music" {
		t.Fatalf("只应保留 /vol2/music，实际 %v", got)
	}
	SyncLogs()
	b, err := os.ReadFile(LogFile())
	if err != nil {
		t.Fatal(err)
	}
	log := string(b)
	for _, want := range []string{"root or mount root", "/vol1/1000", "user home directory"} {
		if !strings.Contains(log, want) {
			t.Fatalf("被丢弃的授权路径未写日志（缺少 %q）：%s", want, log)
		}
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

// 真实启动顺序：EnsureInitialAuth 先把默认配置（含 music_dirs: []）落盘，
// 随后 AdoptAuthorizedPaths 仍应回填 fnOS 授权目录，不能被默认配置误挡。
func TestAdoptAuthorizedPathsAfterEnsureInitialAuth(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TRIM_PKGVAR", dir)
	t.Setenv("TRIM_DATA_ACCESSIBLE_PATHS", "/vol1/music")
	InitPathsForTest()
	if _, created := EnsureInitialAuth(); !created {
		t.Fatal("全新数据目录应创建初始管理员")
	}
	resetConfigCache()
	if configHasUserSetMusicDirs() {
		t.Fatal("初始默认配置不应被当成用户已设置音乐目录")
	}
	if n := AdoptAuthorizedPaths(); n != 1 {
		t.Fatalf("EnsureInitialAuth 之后首次启动仍应回填 1 个目录，实际 %d", n)
	}
	if configHasUserSetMusicDirs() {
		t.Fatal("自动回填不应标记成用户显式设置")
	}
	got := MusicDirs(LoadConfig())
	if len(got) != 1 || got[0] != "/vol1/music" {
		t.Fatalf("回填后的音乐目录=%v", got)
	}
}

func TestAdoptAuthorizedPathsKeepsExplicitUserSet(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TRIM_PKGVAR", dir)
	t.Setenv("TRIM_DATA_ACCESSIBLE_PATHS", "/vol1/music")
	InitPathsForTest()
	if err := os.WriteFile(ConfigFile(), []byte(`{"music_dirs":[],"music_dirs_user_set":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	resetConfigCache()
	if n := AdoptAuthorizedPaths(); n != 0 {
		t.Fatalf("用户显式清空标记为 true 后不应回填，实际 %d", n)
	}
}

func TestEnsureInitialAuthBackfillsMarkerForOldAdmin(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TRIM_PKGVAR", dir)
	t.Setenv("TRIM_DATA_ACCESSIBLE_PATHS", "/vol1/music")
	InitPathsForTest()
	cfg := defaultConfig()
	SetPassword(cfg, "oldpass1")
	delete(cfg, "music_dirs_user_set")
	if err := SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	resetConfigCache()
	if _, created := EnsureInitialAuth(); created {
		t.Fatal("已有管理员时不应新建凭据")
	}
	resetConfigCache()
	if configHasUserSetMusicDirs() {
		t.Fatal("旧管理员缺少 marker 时应补写 false，而不是按已设置处理")
	}
	if n := AdoptAuthorizedPaths(); n != 1 {
		t.Fatalf("旧管理员空目录应回填 1 个授权目录，实际 %d", n)
	}
	got := MusicDirs(LoadConfig())
	if len(got) != 1 || got[0] != "/vol1/music" {
		t.Fatalf("回填后的音乐目录=%v", got)
	}
}

func TestEnsureInitialAuthBackfillKeepsOldAdminCustomDirs(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TRIM_PKGVAR", dir)
	t.Setenv("TRIM_DATA_ACCESSIBLE_PATHS", "/vol1/music")
	InitPathsForTest()
	cfg := defaultConfig()
	SetPassword(cfg, "oldpass1")
	cfg["music_dirs"] = []interface{}{"/vol1/custom"}
	delete(cfg, "music_dirs_user_set")
	if err := SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	resetConfigCache()
	if _, created := EnsureInitialAuth(); created {
		t.Fatal("已有管理员时不应新建凭据")
	}
	resetConfigCache()
	if n := AdoptAuthorizedPaths(); n != 0 {
		t.Fatalf("已有自定义目录不应被授权目录覆盖，实际 %d", n)
	}
	got := MusicDirs(LoadConfig())
	if len(got) != 1 || got[0] != "/vol1/custom" {
		t.Fatalf("应保留旧管理员自定义目录：%v", got)
	}
}

func TestEnsureInitialAuthKeepsExistingTrueMarker(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TRIM_PKGVAR", dir)
	t.Setenv("TRIM_DATA_ACCESSIBLE_PATHS", "/vol1/music")
	InitPathsForTest()
	cfg := defaultConfig()
	SetPassword(cfg, "oldpass1")
	cfg["music_dirs"] = []interface{}{}
	cfg["music_dirs_user_set"] = true
	if err := SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	resetConfigCache()
	if _, created := EnsureInitialAuth(); created {
		t.Fatal("已有管理员时不应新建凭据")
	}
	resetConfigCache()
	if !configHasUserSetMusicDirs() {
		t.Fatal("已有 true 标记不应被覆盖")
	}
	if n := AdoptAuthorizedPaths(); n != 0 {
		t.Fatalf("已有 true 标记不应回填，实际 %d", n)
	}
}
