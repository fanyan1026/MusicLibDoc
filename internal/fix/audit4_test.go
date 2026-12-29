package fix

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// 没有 guess_lrc 时，adopt_lrc 要能自己从 db["orphans"] 里选同目录近似歌名，
// 并把它移走、从待配对列表里删掉（审计第四份 major 2）。
func TestActAdoptLrcPicksOrphanFromDB(t *testing.T) {
	dir := t.TempDir()
	allowMusicDirForTest(t, dir)
	audio := filepath.Join(dir, "周杰伦 - 晴天.flac")
	guess := filepath.Join(dir, "01 - 晴天.lrc")
	other := filepath.Join(dir, "别的歌.lrc")
	if err := os.WriteFile(audio, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(guess, []byte("[00:01.00]第一句"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(other, []byte("[00:01.00]无关"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := store.DbChange(func(_ *model.Library, ch *store.Change) { ch.SetMeta("orphans", []string{other, guess}) }); err != nil {
		t.Fatal(err)
	}
	track := map[string]any{"path": audio, "title": "晴天"}
	msg, err := testActAdoptLrc(track, map[string]any{}, false)
	if err != nil {
		t.Fatalf("应从孤立歌词里自动配对: %v msg=%s", err, msg)
	}
	dest := filepath.Join(dir, "周杰伦 - 晴天.lrc")
	if _, err := os.Stat(dest); err != nil {
		t.Fatalf("目标歌词未生成: %v", err)
	}
	if _, err := os.Stat(other); err != nil {
		t.Fatalf("无关歌词不应被移动: %v", err)
	}
	for _, x := range orphanLrcPaths() {
		if x == guess {
			t.Fatalf("已配对的歌词仍留在待配对列表: %v", x)
		}
		if x == other {
			return
		}
	}
	t.Fatalf("无关歌词不应被从待配对列表删掉")
}

// 改名后主键必须换成新路径哈希，prev_id 保留旧 id（审计第四份 major 1）。
func TestActRenameAudioRecomputesTrackID(t *testing.T) {
	dir := t.TempDir()
	allowMusicDirForTest(t, dir)
	cfg := store.LoadConfig()
	cfg["rename_audio_with_lrc"] = true
	if err := store.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(dir, "14 - 707 (伴奏).flac")
	if err := os.WriteFile(old, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	track := map[string]any{"id": "old-id", "path": old, "name": filepath.Base(old),
		"tag_title": "晴天", "tag_artist": "周杰伦", "tag_album": "七里香", "tag_track": "03"}
	if _, err := testActRenameAudio(track, map[string]any{}, false); err != nil {
		t.Fatal(err)
	}
	dest := track["path"].(string)
	if dest == old {
		t.Fatalf("未改名: %v", dest)
	}
	if track["id"] != scan.TrackID(dest) {
		t.Fatalf("id 未按新路径重算: %v", track["id"])
	}
	if track["prev_id"] != "old-id" {
		t.Fatalf("prev_id 应保留旧 id: %v", track["prev_id"])
	}
}

// 覆盖已有歌词前必须留 .bak（审计第四份 major 3）。
func TestWriteTextWithBackupKeepsOLD(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "song.lrc")
	if err := os.WriteFile(p, []byte("[00:01.00]用户手改过的"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := WriteTextLocked(p, "[00:01.00]机器写入的\n"); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(p + ".bak")
	if err != nil {
		t.Fatalf("覆盖前未留底: %v", err)
	}
	if string(raw) != "[00:01.00]用户手改过的" {
		t.Fatalf("留底内容不对: %q", string(raw))
	}
	// 内容相同不应重写、也不应改动留底
	if err := WriteTextLocked(p, "[00:01.00]机器写入的\n"); err != nil {
		t.Fatal(err)
	}
	raw2, _ := os.ReadFile(p + ".bak")
	if string(raw2) != string(raw) {
		t.Fatalf("空转不应改留底: %q", string(raw2))
	}
	if _, err := os.Stat(p + ".bak"); err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
}

// 备份是覆盖的前置条件：.bak 写不出来时必须中止，不能把用户歌词改成新内容却没有留底。
func TestWriteTextWithBackupAbortsWhenBackupFails(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "song.lrc")
	const oldText = "[00:01.00]用户手改过的"
	if err := os.WriteFile(p, []byte(oldText), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(p+".bak", 0o755); err != nil {
		t.Fatalf("构造备份写入失败场景失败: %v", err)
	}
	if err := WriteTextLocked(p, "[00:01.00]机器写入的\n"); err == nil {
		t.Fatal("备份写入失败时应拒绝覆盖正文")
	}
	got, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != oldText {
		t.Fatalf("备份失败后正文不应被改写，实际 %q", string(got))
	}
}

// WriteTextWithBackupLocked 只供已持锁调用方复用，自身不再加锁，避免嵌套锁死锁；
// 未持锁的调用方应走 WriteTextLocked。
func TestWriteTextWithBackupLockedRequiresCallerLock(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "song.lrc")
	if err := os.WriteFile(p, []byte("[00:01.00]旧歌词"), 0o644); err != nil {
		t.Fatal(err)
	}
	unlock := store.LockPath(p)
	done := make(chan error, 1)
	go func() { done <- WriteTextWithBackupLocked(p, "[00:01.00]新歌词\n") }()
	select {
	case err := <-done:
		unlock()
		if err != nil {
			t.Fatalf("已持锁时调用 WriteTextWithBackupLocked 失败: %v", err)
		}
	case <-time.After(2 * time.Second):
		unlock()
		t.Fatal("WriteTextWithBackupLocked 不应再次获取路径锁")
	}
	got, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "[00:01.00]新歌词\n" {
		t.Fatalf("正文未写入: %q", string(got))
	}
}
