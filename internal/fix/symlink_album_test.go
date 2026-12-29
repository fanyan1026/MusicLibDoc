package fix

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// symlinkDirOrSkip 在 Windows 用无需权限的目录 junction，其它平台用软链。
func symlinkDirOrSkip(t *testing.T, target, link string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
			t.Skipf("本机不能建目录 junction：%v\n%s", err, out)
		}
	} else if err := os.Symlink(target, link); err != nil {
		t.Skipf("本机不能建目录软链：%v", err)
	}
	t.Cleanup(func() { _ = os.Remove(link) })
}

// 库内软链专辑指向另一卷属于受支持布局：歌词保存、文本类动作、改名规划
// 都应按逻辑路径放行；库外路径仍拒绝。写内嵌与导出内嵌也必须过音乐目录边界。
func TestFixAllowsSymlinkAlbumAndGuardsInline(t *testing.T) {
	dir := t.TempDir()
	allowMusicDirForTest(t, dir)
	outsideAlbum := filepath.Join(t.TempDir(), "另一卷", "专辑")
	if err := os.MkdirAll(outsideAlbum, 0o755); err != nil {
		t.Fatal(err)
	}
	albumLink := filepath.Join(dir, "歌手", "软链专辑")
	if err := os.MkdirAll(filepath.Dir(albumLink), 0o755); err != nil {
		t.Fatal(err)
	}
	symlinkDirOrSkip(t, outsideAlbum, albumLink)
	if err := store.UpdateConfig(func(cfg store.Obj) error {
		cfg["allowed_symlink_dirs"] = []interface{}{outsideAlbum}
		return nil
	}); err != nil {
		t.Fatalf("授权软链目标目录失败：%v", err)
	}

	audio := filepath.Join(albumLink, "a.mp3")
	lrc := filepath.Join(albumLink, "a.lrc")
	if err := os.WriteFile(audio, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(lrc, []byte("[00:01.00]旧歌词\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	track := map[string]any{"id": "t1", "path": audio, "lrc_path": lrc}
	tr := testTrackOf(track)
	if !lrcPathOK(&tr) {
		t.Fatal("库内软链专辑里的音频与歌词应通过路径校验")
	}
	if _, _, err := testSaveLyricWithOptions(track, "[00:01.00]新歌词\n", false, core.LyricWriteOptions{}); err != nil {
		t.Fatalf("库内软链专辑应允许保存歌词：%v", err)
	}
	if raw, err := os.ReadFile(lrc); err != nil || !strings.Contains(string(raw), "新歌词") {
		t.Fatalf("歌词未写入软链专辑：%q err=%v", string(raw), err)
	}

	cfg := store.LoadConfig()
	cfg["rename_audio_with_lrc"] = true
	if err := store.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	planTrack := map[string]any{
		"id": "t1", "name": filepath.Base(audio), "path": audio, "lrc_path": lrc,
		"tag_title": "新名", "tag_artist": "歌手",
	}
	pl, err := testPlanRenameMap(planTrack, "rename_audio", map[string]any{})
	if err != nil {
		t.Fatalf("库内软链专辑应允许规划改名：%v", err)
	}
	if core.Str(pl["status"]) != RenamePlan {
		t.Fatalf("改名规划状态不对：%v", pl)
	}
	if got := filepath.Base(core.Str(pl["new_path"])); got != "新名 - 歌手.mp3" {
		t.Fatalf("目标文件名不对：%s", got)
	}
	if move, _ := pl["move_lrc"].(bool); !move {
		t.Fatalf("软链专辑里的歌词应随音频改名：%v", pl)
	}

	outsideDir := t.TempDir()
	outsideAudio := filepath.Join(outsideDir, "out.mp3")
	outsideLrc := filepath.Join(outsideDir, "out.lrc")
	if err := os.WriteFile(outsideAudio, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(outsideLrc, []byte("[00:01.00]库外\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := testActWriteInline(map[string]any{"path": outsideAudio, "lrc_path": outsideLrc}, map[string]any{"overwrite": true}, true); err == nil || !strings.Contains(err.Error(), "不在音乐目录内") {
		t.Fatalf("库外路径写内嵌应被拒绝：%v", err)
	}
	if _, err := testActExportInline(map[string]any{"path": outsideAudio}, map[string]any{}, true); err == nil || !strings.Contains(err.Error(), "不在音乐目录内") {
		t.Fatalf("库外路径导出内嵌应被拒绝：%v", err)
	}
	if _, _, err := testSaveLyricWithOptions(map[string]any{"path": outsideAudio, "lrc_path": outsideLrc}, "[00:01.00]库外\n", false, core.LyricWriteOptions{}); err == nil {
		t.Fatal("库外歌词保存应被拒绝")
	}
}
