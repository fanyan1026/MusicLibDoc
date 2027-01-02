package jobs

// 本地歌词预览/终处理与核对预览的单条分支。这三处决定「本地歌词要不要被覆盖」，
// 之前 0%：finalizeLocalLyric 是整库批量终处理的唯一写入口，路径校验写错就可能
// 改到库外的任意文本文件。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/library"
	"github.com/fanyan1026/MusicLibDoc/internal/match"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// waitDirCheckIdleForTest 注册清理等待：SaveConfig 会把新增音乐目录的写权限探针
// 放到后台异步入队，探测会在目录里创建并删除 .mld-write-test-*。必须在 t.TempDir
// 之后注册（Cleanup 是 LIFO），这样等待会先于临时目录 RemoveAll 执行。
func waitDirCheckIdleForTest(t *testing.T) {
	t.Helper()
	t.Cleanup(func() {
		// Windows CI 慢盘/高负载下后台探测可能超过 5s；只防真卡死，不做性能断言。
		if !store.WaitDirCheckIdle(20 * time.Second) {
			t.Errorf("后台目录探测未在 20s 内收敛，临时目录清理可能竞态")
		}
	})
}

// libraryWithMusicDir 建一个带 music_dirs 的临时曲库目录，返回该目录。
func libraryWithMusicDir(t *testing.T) string {
	t.Helper()
	tempLibrary(t)
	dir := t.TempDir()
	cfg := store.LoadConfig()
	cfg["music_dirs"] = []interface{}{dir}
	if err := store.SaveConfig(cfg); err != nil {
		t.Fatalf("写入配置失败：%v", err)
	}
	waitDirCheckIdleForTest(t)
	return dir
}

func TestPreviewLocalLyric(t *testing.T) {
	dir := libraryWithMusicDir(t)
	audio := filepath.Join(dir, "a.flac")
	lrc := filepath.Join(dir, "a.lrc")
	if err := os.WriteFile(audio, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(lrc, []byte("[00:01.00]你好\n[00:03.00]世界\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	track := map[string]any{"id": "t1", "path": audio, "lrc_path": lrc}
	got := PreviewLocalLyric(codec.TrackFromObj(track), library.Tracks)
	if !strings.Contains(got, "你好") || !strings.Contains(got, "世界") {
		t.Fatalf("预览应返回完整 .lrc 正文：%q", got)
	}

	// 没有歌词路径 / 路径在音乐目录外 → 空串，不读文件
	if got := PreviewLocalLyric(codec.TrackFromObj(map[string]any{"path": audio}), library.Tracks); got != "" {
		t.Fatalf("没有 lrc_path 应返回空：%q", got)
	}
	outside := filepath.Join(t.TempDir(), "outside.lrc")
	if err := os.WriteFile(outside, []byte("[00:01.00]越界"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := PreviewLocalLyric(codec.TrackFromObj(map[string]any{"path": audio, "lrc_path": outside}), library.Tracks); got != "" {
		t.Fatalf("库外歌词不应读出：%q", got)
	}
}

func TestFinalizeLocalLyric(t *testing.T) {
	dir := libraryWithMusicDir(t)
	audio := filepath.Join(dir, "a.flac")
	lrc := filepath.Join(dir, "a.lrc")
	if err := os.WriteFile(audio, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	before := "[00:01.00]你好\n[00:03.00]世界\n"
	if err := os.WriteFile(lrc, []byte(before), 0o600); err != nil {
		t.Fatal(err)
	}

	track := model.Track{ID: "t1", Path: audio, LrcPath: lrc, Title: "测试曲"}
	opt := core.LyricWriteOptions{Zh: "off", Bi: "std", FillMeta: true}

	// dryRun：内容会变（补元数据）但文件必须原样
	changed, err := finalizeLocalLyric(track, opt, true)
	if err != nil {
		t.Fatalf("预检失败：%v", err)
	}
	if !changed {
		t.Fatal("补元数据应当判为有变化")
	}
	raw, _ := os.ReadFile(lrc)
	if string(raw) != before {
		t.Fatalf("dryRun 不应写盘：%q", string(raw))
	}

	// 真写：落盘后内容变化
	if changed, err = finalizeLocalLyric(track, opt, false); err != nil || !changed {
		t.Fatalf("写盘失败：changed=%v err=%v", changed, err)
	}
	raw, _ = os.ReadFile(lrc)
	if string(raw) == before {
		t.Fatal("写盘后内容应已变化")
	}
	// 再跑一次：已经标准化过，不应再报变化（避免无谓写盘刷新 mtime）
	if changed, err := finalizeLocalLyric(track, opt, false); err != nil || changed {
		t.Fatalf("幂等失败：changed=%v err=%v", changed, err)
	}

	// 没有 lrc_path → 什么都不做
	if changed, err := finalizeLocalLyric(model.Track{Path: audio}, opt, false); err != nil || changed {
		t.Fatalf("没有歌词路径应直接返回：changed=%v err=%v", changed, err)
	}

	// 目标在音乐目录外 → 拒绝写入（这是防「改写库外任意文本文件」的边界）
	outsideDir := t.TempDir()
	outsideLrc := filepath.Join(outsideDir, "x.lrc")
	if err := os.WriteFile(outsideLrc, []byte("[00:01.00]越界"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := finalizeLocalLyric(model.Track{Path: audio, LrcPath: outsideLrc}, opt, false); err == nil {
		t.Fatal("库外歌词必须拒绝写入")
	}
}

func TestPreviewOneTrackEarlyBranches(t *testing.T) {
	dir := libraryWithMusicDir(t)

	// 纯音乐：直接跳过
	item := previewOneTrackWithRepo(codec.TrackFromObj(map[string]any{"id": "t1", "name": "a.flac", "instrumental": true}), testRuntime(nil), map[string]model.Album{}, match.AlbumMeta{}, false, library.Tracks)
	if item.Status != "instrumental" || item.ReasonCode != "instrumental_skip" {
		t.Fatalf("纯音乐分支错误：%v", item)
	}

	// 没有平台曲目表 → no_slot，不按歌名换源
	item = previewOneTrackWithRepo(codec.TrackFromObj(map[string]any{"id": "t2", "title": "晴天"}), testRuntime(nil), map[string]model.Album{}, match.AlbumMeta{}, false, library.Tracks)
	if item.Action != "no_slot" || item.ReasonCode != "album_slot_missing" {
		t.Fatalf("无槽位分支错误：%v", item)
	}
	if item.Name != "晴天" {
		t.Fatalf("name 为空时应回落到 title：%v", item.Name)
	}

	// 本地有歌词 + 人工锁定：即使没有槽位也报 locked
	lrc := filepath.Join(dir, "b.lrc")
	audio := filepath.Join(dir, "b.flac")
	if err := os.WriteFile(lrc, []byte("[00:01.00]你好"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(audio, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	locked := codec.TrackFromObj(map[string]any{"id": "t3", "name": "b.flac", "path": audio, "lrc_path": lrc, "perfect": true})
	item = previewOneTrackWithRepo(locked, testRuntime(nil), map[string]model.Album{}, match.AlbumMeta{}, false, library.Tracks)
	if item.Status != "locked" || item.Action != "locked" {
		t.Fatalf("锁定分支错误：%v", item)
	}
	if item.Local == nil || !strings.Contains(item.Local.Text, "你好") {
		t.Fatalf("锁定分支也应带上本地正文：%v", item.Local)
	}
}
