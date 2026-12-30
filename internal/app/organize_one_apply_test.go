package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/intake"
	"github.com/fanyan1026/MusicLibDoc/internal/organize"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func organizeOneCfg(t *testing.T) (root, inbox string, cfg OrganizeOneConfig) {
	t.Helper()
	root = t.TempDir()
	inbox = filepath.Join(root, "inbox")
	if err := os.MkdirAll(inbox, 0o755); err != nil {
		t.Fatal(err)
	}
	return root, inbox, OrganizeOneConfig{Root: root, Inbox: inbox}
}

func writeTestFile(t *testing.T, p, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// writeTestFLAC 写一个只有 STREAMINFO 头的最小合法 FLAC：落位时会用
// media.ReadAudio 校验复制后的文件，纯文本占位会被判成「不是有效的 FLAC 文件」。
func writeTestFLAC(t *testing.T, p string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	buf := []byte("fLaC")
	buf = append(buf, 0x80, 0, 0, 34) // STREAMINFO，last=1
	stream := make([]byte, 34)
	// 44100Hz/双声道/16bit/44100 采样：标签写入库会解析 STREAMINFO，不能被零除。
	stream[10], stream[11], stream[12], stream[13] = 0x0A, 0xC4, 0x43, 0xF0
	stream[14], stream[15], stream[16], stream[17] = 0x00, 0x00, 0xAC, 0x44
	buf = append(buf, stream...)
	buf = append(buf, 0xFF, 0xF8, 0, 0, 0, 0, 0, 0)
	if err := os.WriteFile(p, buf, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestApplyOrganizeOneValidation(t *testing.T) {
	root, inbox, cfg := organizeOneCfg(t)
	src := filepath.Join(inbox, "a.mp3")
	writeTestFile(t, src, "audio")
	dst := filepath.Join(root, "out", "a.mp3")
	cases := []struct {
		name string
		cmd  OrganizeOneCommand
		code string
	}{
		{"missing", OrganizeOneCommand{Config: cfg}, "organize_src_dst_missing"},
		{"root unset", OrganizeOneCommand{Src: src, Dst: dst, Config: OrganizeOneConfig{}}, "organize_target_root_unset"},
		{"outside root", OrganizeOneCommand{Src: src, Dst: filepath.Join(t.TempDir(), "a.mp3"), Config: cfg}, "organize_target_outside_root"},
		{"source missing", OrganizeOneCommand{Src: filepath.Join(inbox, "none.mp3"), Dst: dst, Config: cfg}, "source_file_missing"},
		{"source dir", OrganizeOneCommand{Src: inbox, Dst: dst, Config: cfg}, "organize_source_is_dir"},
		{"not audio", OrganizeOneCommand{Src: filepath.Join(inbox, "a.txt"), Dst: dst, Config: cfg}, "organize_source_not_audio"},
		{"ext mismatch", OrganizeOneCommand{Src: src, Dst: filepath.Join(root, "out", "a.flac"), Config: cfg}, "organize_target_ext_mismatch"},
		{"same path", OrganizeOneCommand{Src: src, Dst: src, Config: cfg}, "organize_same_path"},
		{"target dir", OrganizeOneCommand{Src: src, Dst: filepath.Join(root, "out.mp3"), Config: cfg}, "organize_target_is_dir"},
		{"source outside roots", OrganizeOneCommand{Src: writeOutside(t), Dst: dst, Config: cfg}, "organize_source_outside_roots"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.name == "not audio" {
				writeTestFile(t, filepath.Join(inbox, "a.txt"), "x")
			}
			if tc.name == "target dir" {
				if err := os.MkdirAll(filepath.Join(root, "out.mp3"), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			_, fail := New().Organize.ApplyOne(tc.cmd)
			if fail == nil || fail.Code != tc.code {
				t.Fatalf("want %s, got %+v", tc.code, fail)
			}
		})
	}
}

func writeOutside(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "outside.mp3")
	writeTestFile(t, p, "audio")
	return p
}

func TestApplyOrganizeOneIntegrityFailure(t *testing.T) {
	root, inbox, cfg := organizeOneCfg(t)
	src := filepath.Join(inbox, "a.mp3")
	writeTestFile(t, src, "audio")
	_, fail := New().Organize.ApplyOne(OrganizeOneCommand{
		Src: src, Dst: filepath.Join(root, "out", "a.mp3"), Config: cfg,
		CheckIntegrity: func(string) IngestIntegrityResult {
			return IngestIntegrityResult{
				OK: false, Code: "integrity_bad", Msg: "文件不完整",
				Params: intake.IntegrityPayload{Detail: "解码中断", DetailCode: "integrity_bad"},
			}
		},
	})
	if fail == nil || fail.Code != "integrity_bad" || fail.Msg != "文件不完整" {
		t.Fatalf("完整性失败未返回：%+v", fail)
	}
	if !strings.Contains(string(fail.Params), `"detail_code":"integrity_bad"`) {
		t.Fatalf("失败参数未保留完整性明细：%s", fail.Params)
	}
}

func TestApplyOrganizeOnePlacesAndWarns(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	root, inbox, cfg := organizeOneCfg(t)
	src := filepath.Join(inbox, "a.mp3")
	writeTestFile(t, src, "\xff\xfb\x90\x64\x00\x00\x00\x00")
	dst := filepath.Join(root, "out", "a.mp3")
	rescan := ""
	res, fail := New().Organize.ApplyOne(OrganizeOneCommand{
		Src: src, Dst: dst, Config: cfg,
		CheckIntegrity: func(string) IngestIntegrityResult {
			return IngestIntegrityResult{OK: true, Warning: &IngestIntegrityWarning{Text: "时长偏短", Code: "duration_short"}}
		},
		RequestRescan: func(dir string) { rescan = dir },
	})
	if fail != nil {
		t.Fatalf("入库失败：%+v", fail)
	}
	if res.Outcome.Status != organize.ExecPlaced || res.IntegrityWarning != "时长偏短" || res.IntegrityWarningCode != "duration_short" {
		t.Fatalf("入库结果错误：%+v", res)
	}
	if _, err := os.Stat(dst); err != nil {
		t.Fatalf("目标文件不存在：%v", err)
	}
	if rescan != filepath.Dir(dst) {
		t.Fatalf("应请求补扫目标目录，got %q", rescan)
	}
}

// 库内专辑目录软链到另一卷时，手动入库的源文件逻辑路径仍在音乐目录内，
// 必须允许作为源；SafeInsideLoose 只在末级是文件软链时才拒绝。
func TestApplyOrganizeOneAllowsSymlinkedAlbumSource(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	root, _, cfg := organizeOneCfg(t)
	realAlbum := t.TempDir()
	writeTestFLAC(t, filepath.Join(realAlbum, "song.flac"))
	logicalAlbum := filepath.Join(root, "歌手", "专辑")
	if err := os.MkdirAll(filepath.Dir(logicalAlbum), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(logicalAlbum) })
	if err := os.Symlink(realAlbum, logicalAlbum); err != nil {
		t.Skipf("当前系统不允许创建软链: %v", err)
	}
	store.SetAllowedSymlinkTargetsForTest([]string{realAlbum})
	t.Cleanup(func() { store.SetAllowedSymlinkTargetsForTest(nil) })
	src := filepath.Join(logicalAlbum, "song.flac")
	if !New().Organize.SourceAllowed(cfg, src) {
		t.Fatal("库内软链专辑里的普通源文件应允许手动入库")
	}
	dst := filepath.Join(root, "out", "song.flac")
	res, fail := New().Organize.ApplyOne(OrganizeOneCommand{
		Src: src, Dst: dst, Config: cfg, DeleteSource: true,
		CheckIntegrity: func(string) IngestIntegrityResult { return IngestIntegrityResult{OK: true} },
	})
	if fail != nil {
		t.Fatalf("软链专辑源手动入库被误拒：%+v", fail)
	}
	if res.Outcome.Status != organize.ExecPlaced {
		t.Fatalf("应落位成功，实际 %+v", res.Outcome)
	}
}
