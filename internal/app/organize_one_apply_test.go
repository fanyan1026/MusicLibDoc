package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/organize"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func organizeOneCfg(t *testing.T) (root, inbox string, cfg core.Obj) {
	t.Helper()
	root = t.TempDir()
	inbox = filepath.Join(root, "inbox")
	if err := os.MkdirAll(inbox, 0o755); err != nil {
		t.Fatal(err)
	}
	return root, inbox, core.Obj{"organize": core.Obj{"root": root, "inbox": inbox}}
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
		{"missing", OrganizeOneCommand{Cfg: cfg}, "organize_src_dst_missing"},
		{"root unset", OrganizeOneCommand{Src: src, Dst: dst, Cfg: core.Obj{}}, "organize_target_root_unset"},
		{"outside root", OrganizeOneCommand{Src: src, Dst: filepath.Join(t.TempDir(), "a.mp3"), Cfg: cfg}, "organize_target_outside_root"},
		{"source missing", OrganizeOneCommand{Src: filepath.Join(inbox, "none.mp3"), Dst: dst, Cfg: cfg}, "source_file_missing"},
		{"source dir", OrganizeOneCommand{Src: inbox, Dst: dst, Cfg: cfg}, "organize_source_is_dir"},
		{"not audio", OrganizeOneCommand{Src: filepath.Join(inbox, "a.txt"), Dst: dst, Cfg: cfg}, "organize_source_not_audio"},
		{"ext mismatch", OrganizeOneCommand{Src: src, Dst: filepath.Join(root, "out", "a.flac"), Cfg: cfg}, "organize_target_ext_mismatch"},
		{"same path", OrganizeOneCommand{Src: src, Dst: src, Cfg: cfg}, "organize_same_path"},
		{"target dir", OrganizeOneCommand{Src: src, Dst: filepath.Join(root, "out.mp3"), Cfg: cfg}, "organize_target_is_dir"},
		{"source outside roots", OrganizeOneCommand{Src: writeOutside(t), Dst: dst, Cfg: cfg}, "organize_source_outside_roots"},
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
			_, fail := ApplyOrganizeOne(tc.cmd)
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
	_, fail := ApplyOrganizeOne(OrganizeOneCommand{
		Src: src, Dst: filepath.Join(root, "out", "a.mp3"), Cfg: cfg,
		CheckIntegrity: func(core.Obj, string) IngestIntegrityResult {
			return IngestIntegrityResult{OK: false, Code: "integrity_bad", Msg: "文件不完整"}
		},
	})
	if fail == nil || fail.Code != "integrity_bad" || fail.Msg != "文件不完整" {
		t.Fatalf("完整性失败未返回：%+v", fail)
	}
}

func TestApplyOrganizeOnePlacesAndWarns(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	root, inbox, cfg := organizeOneCfg(t)
	src := filepath.Join(inbox, "a.mp3")
	writeTestFile(t, src, "audio")
	dst := filepath.Join(root, "out", "a.mp3")
	rescan := ""
	res, fail := ApplyOrganizeOne(OrganizeOneCommand{
		Src: src, Dst: dst, Cfg: cfg,
		CheckIntegrity: func(core.Obj, string) IngestIntegrityResult {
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
