package fix

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// 规划必须与执行同源：同一首曲目在 PlanRenameAction 里算出的目标路径，
// 要和 ActRenameLrc / ActRenameAudio 真正 rename 出来的路径一致。

func planRename(track map[string]any, issue map[string]any) (map[string]any, error) {
	return testPlanRenameMap(track, core.Str(issue["fix"]), issue)
}

func TestPlanRenameLrcPlan(t *testing.T) {
	dir := t.TempDir()
	allowMusicDirForTest(t, dir)
	audio := filepath.Join(dir, "14 - 707 (伴奏).flac")
	old := filepath.Join(dir, "伴奏.lrc")
	if err := os.WriteFile(old, []byte("[00:01.00]第一句"), 0o644); err != nil {
		t.Fatal(err)
	}
	track := map[string]any{"id": "t1", "name": filepath.Base(audio), "path": audio, "lrc_path": old}
	issue := map[string]any{"code": "filename_mismatch", "fix": "rename_lrc", "extra": map[string]any{"expected_name": "14 - 707 (伴奏).lrc"}}
	pl, err := planRename(track, issue)
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(dir, "14 - 707 (伴奏).lrc")
	if pl["kind"] != RenameKindLrc || pl["status"] != RenamePlan {
		t.Fatalf("kind/status 不符: %v", pl)
	}
	if pl["new_path"] != want {
		t.Fatalf("目标名 %v, want %v", pl["new_path"], want)
	}
	// 与执行结果对齐。
	if _, err := testActRenameLrc(track, issue, false); err != nil {
		t.Fatal(err)
	}
	if track["lrc_path"] != want {
		t.Fatalf("执行侧写到了 %v, 规划给的是 %v", track["lrc_path"], want)
	}
}

func TestPlanRenameLrcSkipWhenMatched(t *testing.T) {
	dir := t.TempDir()
	allowMusicDirForTest(t, dir)
	audio := filepath.Join(dir, "晴天.flac")
	lrc := filepath.Join(dir, "晴天.lrc")
	pl, err := planRename(map[string]any{"id": "t2", "path": audio, "lrc_path": lrc}, map[string]any{"fix": "rename_lrc"})
	if err != nil {
		t.Fatal(err)
	}
	if pl["status"] != RenameSkip {
		t.Fatalf("已规范命名应 skip: %v", pl)
	}
}

func TestPlanRenameLrcAdoptWhenTargetExists(t *testing.T) {
	dir := t.TempDir()
	allowMusicDirForTest(t, dir)
	audio := filepath.Join(dir, "晴天.flac")
	old := filepath.Join(dir, "伴奏.lrc")
	target := filepath.Join(dir, "晴天.lrc")
	for _, p := range []string{audio, old, target} {
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	track := map[string]any{"id": "t3", "path": audio, "lrc_path": old}
	pl, err := planRename(track, map[string]any{"fix": "rename_lrc"})
	if err != nil {
		t.Fatal(err)
	}
	if pl["kind"] != RenameKindAdopt || pl["adopt_path"] != target {
		t.Fatalf("目标已存在应标 adopt: %v", pl)
	}
	if pl["new_path"] != old {
		t.Fatalf("adopt 不应移动歌词: %v", pl)
	}
}

func TestPlanRenameAdoptNamedLrcRequiresTarget(t *testing.T) {
	dir := t.TempDir()
	allowMusicDirForTest(t, dir)
	track := map[string]any{"id": "t4", "path": filepath.Join(dir, "晴天.flac"), "lrc_path": filepath.Join(dir, "伴奏.lrc")}
	if _, err := planRename(track, map[string]any{"fix": "adopt_named_lrc", "extra": map[string]any{"target_lrc": filepath.Join(dir, "不存在.lrc")}}); err == nil {
		t.Fatal("目标歌词不存在时应报错")
	}
	if _, err := planRename(track, map[string]any{"fix": "adopt_named_lrc"}); err == nil {
		t.Fatal("缺 target_lrc 时应报错")
	}
	target := filepath.Join(dir, "晴天.lrc")
	if err := os.WriteFile(target, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	pl, err := planRename(track, map[string]any{"fix": "adopt_named_lrc", "extra": map[string]any{"target_lrc": target}})
	if err != nil {
		t.Fatal(err)
	}
	if pl["kind"] != RenameKindAdopt || pl["adopt_path"] != target || pl["status"] != RenamePlan {
		t.Fatalf("adopt_named_lrc 规划不符: %v", pl)
	}
}

func TestPlanRenameAudioRequiresConfig(t *testing.T) {
	dir := t.TempDir()
	allowMusicDirForTest(t, dir)
	audio := filepath.Join(dir, "旧名.flac")
	if err := os.WriteFile(audio, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	track := map[string]any{"id": "t5", "path": audio, "tag_title": "晴天", "tag_artist": "周杰伦", "tag_track": "01"}
	if _, err := planRename(track, map[string]any{"fix": "rename_audio"}); err == nil {
		t.Fatal("未开启 rename_audio_with_lrc 时应拒绝")
	}
	cfg := store.LoadConfig()
	cfg["rename_audio_with_lrc"] = true
	if err := store.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	pl, err := planRename(track, map[string]any{"fix": "rename_audio"})
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(dir, "001 - 晴天 - 周杰伦.flac")
	if pl["new_path"] != want || pl["kind"] != RenameKindAudio {
		t.Fatalf("音频目标名 %v, want %v", pl["new_path"], want)
	}
	if mv, _ := pl["move_lrc"].(bool); mv {
		t.Fatalf("旧名.flac 的同名歌词不存在，不应联动移动歌词: %v", pl)
	}
}

func TestPlanRenameAudioConflict(t *testing.T) {
	dir := t.TempDir()
	allowMusicDirForTest(t, dir)
	cfg := store.LoadConfig()
	cfg["rename_audio_with_lrc"] = true
	if err := store.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	audio := filepath.Join(dir, "旧名.flac")
	dest := filepath.Join(dir, "001 - 晴天 - 周杰伦.flac")
	for _, p := range []string{audio, dest} {
		if err := os.WriteFile(p, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	pl, err := planRename(map[string]any{"id": "t6", "path": audio, "tag_title": "晴天", "tag_artist": "周杰伦", "tag_track": "01"}, map[string]any{"fix": "rename_audio"})
	if err != nil {
		t.Fatal(err)
	}
	if pl["status"] != RenameConflict {
		t.Fatalf("目标已存在应标冲突: %v", pl)
	}
}

func TestPlanRenameRejectsOutsideMusicDir(t *testing.T) {
	dir := t.TempDir()
	allowMusicDirForTest(t, dir)
	outside := filepath.Join(t.TempDir(), "伴奏.lrc")
	track := map[string]any{"id": "t7", "path": filepath.Join(dir, "晴天.flac"), "lrc_path": outside}
	if _, err := planRename(track, map[string]any{"fix": "rename_lrc"}); err == nil {
		t.Fatal("音乐目录外的歌词应被拒绝")
	}
}
