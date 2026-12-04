package fix

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// 预览必须与执行同源：同一首曲目在 PlanRename 里算出的 dest，
// 要和 ActRenameLrc 真正 rename 出来的路径一致。

func TestPlanRenameLrcPlan(t *testing.T) {
	dir := t.TempDir()
	allowMusicDirForTest(t, dir)
	audio := filepath.Join(dir, "14 - 707 (伴奏).flac")
	old := filepath.Join(dir, "伴奏.lrc")
	if err := os.WriteFile(old, []byte("[00:01.00]第一句"), 0o644); err != nil {
		t.Fatal(err)
	}
	track := Obj{"id": "t1", "name": filepath.Base(audio), "path": audio, "lrc_path": old}
	issue := Obj{"code": "filename_mismatch", "fix": "rename_lrc", "extra": Obj{"expected_name": "14 - 707 (伴奏).lrc"}}
	pl, err := PlanRename(track, issue, NewRenameScope())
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
	if _, err := ActRenameLrc(track, issue, false); err != nil {
		t.Fatal(err)
	}
	if track["lrc_path"] != want {
		t.Fatalf("执行侧写到了 %v, 预览给的是 %v", track["lrc_path"], want)
	}
}

func TestPlanRenameLrcSkipWhenMatched(t *testing.T) {
	dir := t.TempDir()
	allowMusicDirForTest(t, dir)
	audio := filepath.Join(dir, "晴天.flac")
	lrc := filepath.Join(dir, "晴天.lrc")
	pl, err := PlanRename(Obj{"id": "t2", "path": audio, "lrc_path": lrc}, Obj{"fix": "rename_lrc"}, NewRenameScope())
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
	track := Obj{"id": "t3", "path": audio, "lrc_path": old}
	pl, err := PlanRename(track, Obj{"fix": "rename_lrc"}, NewRenameScope())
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
	track := Obj{"id": "t4", "path": filepath.Join(dir, "晴天.flac"), "lrc_path": filepath.Join(dir, "伴奏.lrc")}
	if _, err := PlanRename(track, Obj{"fix": "adopt_named_lrc", "extra": Obj{"target_lrc": filepath.Join(dir, "不存在.lrc")}}, NewRenameScope()); err == nil {
		t.Fatal("目标歌词不存在时应报错")
	}
	missing := filepath.Join(dir, "晴天.lrc")
	if _, err := PlanRename(track, Obj{"fix": "adopt_named_lrc"}, NewRenameScope()); err == nil {
		t.Fatal("缺 target_lrc 时应报错")
	}
	_ = missing
	target := filepath.Join(dir, "晴天.lrc")
	if err := os.WriteFile(target, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	pl, err := PlanRename(track, Obj{"fix": "adopt_named_lrc", "extra": Obj{"target_lrc": target}}, NewRenameScope())
	if err != nil {
		t.Fatal(err)
	}
	if pl["kind"] != RenameKindAdopt || pl["adopt_path"] != target || pl["status"] != RenamePlan {
		t.Fatalf("adopt_named_lrc 预览不符: %v", pl)
	}
}

func TestPlanRenameAudioRequiresConfig(t *testing.T) {
	dir := t.TempDir()
	allowMusicDirForTest(t, dir)
	audio := filepath.Join(dir, "旧名.flac")
	if err := os.WriteFile(audio, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	track := Obj{"id": "t5", "path": audio, "tag_title": "晴天", "tag_artist": "周杰伦", "tag_track": "01"}
	if _, err := PlanRename(track, Obj{"fix": "rename_audio"}, NewRenameScope()); err == nil {
		t.Fatal("未开启 rename_audio_with_lrc 时应拒绝")
	}
	cfg := store.LoadConfig()
	cfg["rename_audio_with_lrc"] = true
	if err := store.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	pl, err := PlanRename(track, Obj{"fix": "rename_audio"}, NewRenameScope())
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
	pl, err := PlanRename(Obj{"id": "t6", "path": audio, "tag_title": "晴天", "tag_artist": "周杰伦", "tag_track": "01"}, Obj{"fix": "rename_audio"}, NewRenameScope())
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
	track := Obj{"id": "t7", "path": filepath.Join(dir, "晴天.flac"), "lrc_path": outside}
	if _, err := PlanRename(track, Obj{"fix": "rename_lrc"}, NewRenameScope()); err == nil {
		t.Fatal("音乐目录外的歌词应被拒绝")
	}
}

func TestFinalizeRenameItemBatchConflict(t *testing.T) {
	dir := t.TempDir()
	allowMusicDirForTest(t, dir)
	scope := NewRenameScope()
	audio := filepath.Join(dir, "晴天.flac")
	d1 := filepath.Join(dir, "a.lrc")
	d2 := filepath.Join(dir, "b.lrc")
	for _, p := range []string{d1, d2} {
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	i1, err := PlanRename(Obj{"id": "a", "path": audio, "lrc_path": d1}, Obj{"fix": "rename_lrc"}, scope)
	if err != nil {
		t.Fatal(err)
	}
	i1 = FinalizeRenameItem(i1, scope)
	i2, err := PlanRename(Obj{"id": "b", "path": audio, "lrc_path": d2}, Obj{"fix": "rename_lrc"}, scope)
	if err != nil {
		t.Fatal(err)
	}
	i2 = FinalizeRenameItem(i2, scope)
	if i1["status"] != RenamePlan {
		t.Fatalf("第一条应可执行: %v", i1)
	}
	if i2["status"] != RenameConflict {
		t.Fatalf("批内同名应标冲突: %v", i2)
	}
}
