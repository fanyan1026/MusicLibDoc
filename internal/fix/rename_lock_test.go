package fix

// 音频改名要同时锁住旧/新音频与随行歌词路径，避免与写标签、保存歌词并发改名时
// 在旧路径写出幽灵文件或互相覆盖。

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func TestActRenameAudioHoldsAudioAndLyricLocks(t *testing.T) {
	dir := t.TempDir()
	allowMusicDirForTest(t, dir)
	cfg := store.LoadConfig()
	cfg["rename_audio_with_lrc"] = true
	cfg["music_dirs"] = []string{dir}
	if err := store.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	audio := filepath.Join(dir, "旧名字.flac")
	oldLrc := filepath.Join(dir, "旧名字.lrc")
	newAudio := filepath.Join(dir, "003 - 晴天 - 周杰伦.flac")
	newLrc := filepath.Join(dir, "003 - 晴天 - 周杰伦.lrc")
	if err := os.WriteFile(audio, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(oldLrc, []byte("[00:01.00]第一句"), 0o644); err != nil {
		t.Fatal(err)
	}
	oldHook := SidecarMoved
	t.Cleanup(func() { SidecarMoved = oldHook })
	var waits []chan func()
	t.Cleanup(func() {
		for _, ch := range waits {
			select {
			case u := <-ch:
				u()
			case <-time.After(time.Second):
			}
		}
	})
	SidecarMoved = func(_, _ string) {
		for _, p := range []string{audio, newAudio, oldLrc, newLrc} {
			ch := make(chan func(), 1)
			go func(path string) { ch <- store.LockPath(path) }(p)
			waits = append(waits, ch)
			select {
			case u := <-ch:
				u()
				t.Errorf("歌词改名回调期间路径未被锁住：%s", filepath.Base(p))
			case <-time.After(100 * time.Millisecond):
			}
		}
	}
	track := map[string]any{
		"id": "t1", "path": audio, "lrc_path": oldLrc, "lrc_name": "旧名字.lrc",
		"tag_track": "3", "tag_title": "晴天", "tag_artist": "周杰伦",
	}
	if _, err := testActRenameAudio(track, map[string]any{}, false); err != nil {
		t.Fatalf("改名失败：%v", err)
	}
	if _, err := os.Stat(newAudio); err != nil {
		t.Fatalf("音频未改名：%v", err)
	}
	if _, err := os.Stat(newLrc); err != nil {
		t.Fatalf("歌词未跟随改名：%v", err)
	}
}
