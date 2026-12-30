package app

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/intake"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// 每个 app 服务至少有一组直接用例测试：覆盖成功路径和一个主要失败分支。
func TestCatalogServiceUseCases(t *testing.T) {
	withLibrary(t, fixtureLibrary())
	s := New()

	if al, ok := s.Catalog.Album("a1", false); !ok || al.ID != "a1" {
		t.Fatalf("Catalog.Album 成功分支失败：ok=%v album=%+v", ok, al)
	}
	if _, ok := s.Catalog.Album("missing", false); ok {
		t.Fatal("Catalog.Album 不存在时应返回 false")
	}
	if snap := s.Catalog.LibrarySnapshot(false, false); snap == nil || len(snap.Albums) != 1 {
		t.Fatalf("Catalog.LibrarySnapshot 成功分支失败：%+v", snap)
	}
	if _, ok := s.Catalog.Track("missing", false); ok {
		t.Fatal("Catalog.Track 不存在时应返回 false")
	}
}

func TestTracksServiceUseCases(t *testing.T) {
	s := New()
	var img bytes.Buffer
	if err := png.Encode(&img, image.NewRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatalf("编码测试 PNG 失败：%v", err)
	}
	got, fail := s.Tracks.DecodeCoverRaw(base64.StdEncoding.EncodeToString(img.Bytes()))
	if fail != nil || len(got) == 0 {
		t.Fatalf("Tracks.DecodeCoverRaw 成功分支失败：got=%d fail=%+v", len(got), fail)
	}
	if _, fail := s.Tracks.DecodeCoverRaw("这不是 base64"); fail == nil || fail.Code != "cover_invalid_base64" {
		t.Fatalf("Tracks.DecodeCoverRaw 非法输入应拒绝：%+v", fail)
	}
}

func TestLyricsServiceUseCases(t *testing.T) {
	s := New()
	if ms, fail := s.Lyrics.ParseOffsetMS(float64(1200)); fail != nil || ms != 1200 {
		t.Fatalf("Lyrics.ParseOffsetMS 成功分支失败：ms=%d fail=%+v", ms, fail)
	}
	if _, fail := s.Lyrics.ParseOffsetMS(float64(1.5)); fail == nil || fail.Code != "lyrics_offset_invalid" {
		t.Fatalf("Lyrics.ParseOffsetMS 非整数应拒绝：%+v", fail)
	}
	if _, fail := s.Lyrics.ParseOffsetMS(float64(3600001)); fail == nil || fail.Status != 400 {
		t.Fatalf("Lyrics.ParseOffsetMS 越界应拒绝：%+v", fail)
	}
}

func TestOrganizeServiceUseCases(t *testing.T) {
	root := t.TempDir()
	inbox := filepath.Join(root, "inbox")
	music := filepath.Join(root, "music")
	outside := t.TempDir()
	for _, dir := range []string{inbox, music} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("创建目录失败：%v", err)
		}
	}
	src := filepath.Join(inbox, "album", "01.flac")
	if err := os.MkdirAll(filepath.Dir(src), 0o755); err != nil {
		t.Fatalf("创建源目录失败：%v", err)
	}
	if err := os.WriteFile(src, []byte("audio"), 0o644); err != nil {
		t.Fatalf("写测试文件失败：%v", err)
	}
	cfg := OrganizeOneConfig{Root: root, Inbox: inbox, MusicDirs: []string{music}}
	s := New()
	if !s.Organize.SourceAllowed(cfg, src) {
		t.Fatal("Organize.SourceAllowed 应允许待整理目录内的源文件")
	}
	if s.Organize.SourceAllowed(cfg, filepath.Join(outside, "evil.flac")) {
		t.Fatal("Organize.SourceAllowed 应拒绝范围外源文件")
	}
	if _, _, fail := s.Organize.TagBatchList(nil); fail == nil {
		t.Fatal("Organize.TagBatchList 缺少 srcs 应失败")
	}
}

func TestIntakeServiceUseCases(t *testing.T) {
	s := New()
	all := []intake.Entry{{ID: "a"}, {ID: "b"}}
	page, hasMore := s.Intake.Page(all, 0, 1)
	if len(page) != 1 || !hasMore {
		t.Fatalf("Intake.Page 成功分支失败：page=%+v hasMore=%v", page, hasMore)
	}
	if _, fail := s.Intake.Revert(IntakeRevertCommand{}); fail == nil || fail.Code != "intake_record_id_missing" {
		t.Fatalf("Intake.Revert 缺少 id 应失败：%+v", fail)
	}
	if _, fail := s.Intake.Move(IntakeMoveCommand{}); fail == nil || fail.Code != "intake_move_fields_missing" {
		t.Fatalf("Intake.Move 缺少参数应失败：%+v", fail)
	}
}

func TestConfigServiceUseCases(t *testing.T) {
	useTempConfig(t, nil)
	if err := os.MkdirAll(store.DataDir(), 0o755); err != nil {
		t.Fatalf("创建临时数据目录失败：%v", err)
	}
	s := New()
	if warns := s.Config.BroadMusicDirWarnings(map[string]any{"music_dirs": []interface{}{"/vol1"}}); len(warns) != 1 {
		t.Fatalf("Config.BroadMusicDirWarnings 成功分支失败：%v", warns)
	}
	if _, fail := s.Config.SaveConfig(ConfigSaveCommand{Body: map[string]any{}}); fail == nil || fail.Status != 400 {
		t.Fatalf("Config.SaveConfig 空补丁应失败：%+v", fail)
	}
	if err := s.Config.WritePortValue(8099); err != nil {
		t.Fatalf("Config.WritePortValue 成功分支失败：%v", err)
	}
}

func TestMediaServiceUseCases(t *testing.T) {
	s := New()
	status := s.Media.CoverGCStatus(context.Background(), false, func() bool { return true })
	if !status.JobBusy {
		t.Fatalf("Media.CoverGCStatus 成功分支失败：%+v", status)
	}
	missing := model.Track{ID: "missing", Path: filepath.Join(t.TempDir(), "missing.flac")}
	if _, err := s.Media.TrackSpectrum(missing, "", "", 0); err == nil {
		t.Fatal("Media.TrackSpectrum 文件不存在时应失败")
	}
}

func TestDiagServiceUseCases(t *testing.T) {
	useTempConfig(t, nil)
	s := New()
	if view := s.Diag.SourcesSnapshot(); len(view.Sources) == 0 {
		t.Fatalf("Diag.SourcesSnapshot 成功分支失败：%+v", view)
	}
	if out := s.Diag.DiagAudio("missing", DiagAudioDeps{}); out["step"] != "track_missing" {
		t.Fatalf("Diag.DiagAudio 缺失曲目应返回 track_missing：%+v", out)
	}
}
