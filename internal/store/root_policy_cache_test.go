package store

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func saveMusicDirs(t *testing.T, root string) {
	t.Helper()
	if err := SaveConfig(Obj{"music_dirs": []interface{}{root}}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if !WaitDirCheckIdle(5 * time.Second) {
			t.Errorf("后台目录探测未在 5s 内收敛，临时目录清理可能竞态")
		}
	})
}

func writeSongUnder(t *testing.T, root, name string) string {
	t.Helper()
	p := filepath.Join(root, "album", name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// 根策略必须随配置快照缓存：连续读取返回同一不可变策略，保存新配置后旧快照
// 保持只读不变、新读取切换根列表，同时配置版本号单调递增。
func TestLoadRootPolicyCachesAndRefreshesOnSave(t *testing.T) {
	setupConfigDir(t)
	root1, root2 := t.TempDir(), t.TempDir()
	song1 := writeSongUnder(t, root1, "one.flac")
	song2 := writeSongUnder(t, root2, "two.flac")
	saveMusicDirs(t, root1)

	p1 := LoadRootPolicy()
	if again := LoadRootPolicy(); again != p1 {
		t.Fatal("配置未变化时 LoadRootPolicy 应复用同一策略快照")
	}
	if !p1.CheckLoose(song1).Allow || p1.CheckLoose(song2).Allow {
		t.Fatalf("根1策略判定异常: song1=%+v song2=%+v", p1.CheckLoose(song1), p1.CheckLoose(song2))
	}
	v1 := ConfigSnapshotVersion()

	saveMusicDirs(t, root2)
	p2 := LoadRootPolicy()
	if p2 == p1 {
		t.Fatal("保存 music_dirs 后策略快照必须重建")
	}
	if !p2.CheckLoose(song2).Allow || p2.CheckLoose(song1).Allow {
		t.Fatalf("根2策略判定异常: song1=%+v song2=%+v", p2.CheckLoose(song1), p2.CheckLoose(song2))
	}
	if !p1.CheckLoose(song1).Allow {
		t.Fatal("已发出的旧策略快照不应被后续保存改写")
	}
	if v2 := ConfigSnapshotVersion(); v2 <= v1 {
		t.Fatalf("配置快照版本应递增: %d -> %d", v1, v2)
	}
}

// 外部手工改 config.json 后，下一次 LoadRootPolicy 必须通过配置签名发现变化并重建策略。
func TestLoadRootPolicyPicksUpExternalConfigEdit(t *testing.T) {
	dir := setupConfigDir(t)
	root1, root2 := t.TempDir(), t.TempDir()
	song1 := writeSongUnder(t, root1, "one.flac")
	song2 := writeSongUnder(t, root2, "two.flac")
	saveMusicDirs(t, root1)
	p1 := LoadRootPolicy()

	body, err := json.Marshal(Obj{"music_dirs": []interface{}{root2}})
	if err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(dir, "config.json")
	if err := os.WriteFile(cfgPath, body, 0o600); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(cfgPath, future, future); err != nil {
		t.Fatal(err)
	}
	p2 := LoadRootPolicy()
	if p2 == p1 {
		t.Fatal("外部修改配置后策略快照必须重建")
	}
	if !p2.CheckLoose(song2).Allow || p2.CheckLoose(song1).Allow {
		t.Fatalf("外部修改后根列表未生效: song1=%+v song2=%+v", p2.CheckLoose(song1), p2.CheckLoose(song2))
	}
}

// 恢复备份会替换整个配置，恢复后的路径策略必须立即按恢复内容重建。
func TestLoadRootPolicyRefreshesAfterRestore(t *testing.T) {
	dir := setupConfigDir(t)
	root1, root2 := t.TempDir(), t.TempDir()
	song1 := writeSongUnder(t, root1, "one.flac")
	song2 := writeSongUnder(t, root2, "two.flac")
	saveMusicDirs(t, root1)
	p1 := LoadRootPolicy()
	if !p1.CheckLoose(song1).Allow {
		t.Fatalf("恢复前根1应允许: %+v", p1.CheckLoose(song1))
	}

	body, err := json.Marshal(Obj{"music_dirs": []interface{}{root2}})
	if err != nil {
		t.Fatal(err)
	}
	lastGood := filepath.Join(dir, "config.json.lastgood")
	if err := os.WriteFile(lastGood, body, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := RestoreConfigBackup("lastgood"); err != nil {
		t.Fatal(err)
	}
	p2 := LoadRootPolicy()
	if p2 == p1 {
		t.Fatal("恢复配置后策略快照必须重建")
	}
	if !p2.CheckLoose(song2).Allow || p2.CheckLoose(song1).Allow {
		t.Fatalf("恢复后的根列表未生效: song1=%+v song2=%+v", p2.CheckLoose(song1), p2.CheckLoose(song2))
	}
}

// 运行时直接替换白名单快照（测试钩子/兼容入口）后，缓存策略必须按新白名单重建，
// 且旧策略对象保持不可变。
func TestLoadRootPolicyRefreshesWhenAllowedSymlinksChange(t *testing.T) {
	setupConfigDir(t)
	root, outside := t.TempDir(), t.TempDir()
	link := filepath.Join(root, "linked-album")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("当前系统不允许创建软链: %v", err)
	}
	saveMusicDirs(t, root)
	p1 := LoadRootPolicy()
	if p1.CheckLoose(link).Allow {
		t.Fatalf("未授权库外软链不应放行: %+v", p1.CheckLoose(link))
	}

	SetAllowedSymlinkTargetsForTest([]string{outside})
	t.Cleanup(func() { SetAllowedSymlinkTargetsForTest(nil) })
	p2 := LoadRootPolicy()
	if p2 == p1 || !p2.CheckLoose(link).Allow {
		t.Fatalf("白名单更新后应重建策略并放行软链: %+v", p2.CheckLoose(link))
	}
	if p1.CheckLoose(link).Allow {
		t.Fatal("旧策略快照不应被白名单更新改写")
	}

	SetAllowedSymlinkTargetsForTest(nil)
	p3 := LoadRootPolicy()
	if p3 == p2 || p3.CheckLoose(link).Allow {
		t.Fatalf("清空白名单后应拒绝软链: %+v", p3.CheckLoose(link))
	}
}
