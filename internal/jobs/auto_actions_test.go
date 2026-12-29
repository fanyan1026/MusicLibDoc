package jobs

// 自动修复「该动哪些文件」的闸门：autoActs 挑动作、actionAllowed 逐条判权限。
// 这两处判错就是自动流程改错文件（尤其是改了自动整理落位的曲目文件名），
// 所以按「跳过项 / 开关 / 归属」三类边界逐条钉住。

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func autoRunFor(cfg map[string]any, opt core.LyricWriteOptions, tagFix bool) *autoRun {
	return &autoRun{cfgSnap: store.ConfigFromObj(cfg), lyricOpt: opt, doTagFix: tagFix}
}

func TestAutoActsSkipsDownloadManualAndDuplicates(t *testing.T) {
	a := autoRunFor(map[string]any{}, core.LyricWriteOptions{Bi: "merge"}, true)
	rec := map[string]any{"path": "/music/a/b.flac"}
	scan.SetIssues(rec, []map[string]any{
		{"code": "lrc_meta_missing", "fix": "fix_lrc_meta"},
		{"code": "lrc_wrong", "fix": "download_lyric"},                       // 下载动作不归自动修复
		{"code": "traditional_text", "fix": "to_simplified", "manual": true}, // 人工项不自动做
		{"code": "tag_mismatch", "fix": "fix_tags"},
		{"code": "lrc_no_title", "fix": "fix_lrc_meta"}, // 同动作去重
	})
	acts := a.autoActs(model.TrackFromObj(rec))
	if len(acts) != 2 || acts[0] != "fix_lrc_meta" || acts[1] != "fix_tags" {
		t.Fatalf("应只保留去重后的可自动动作，实际 %v", acts)
	}
}

func TestActionAllowedRespectsLyricOptions(t *testing.T) {
	rec := model.Track{Path: "/music/a/b.flac"}

	// 简繁：只有用户选了方向才做。
	a := autoRunFor(map[string]any{}, core.LyricWriteOptions{Zh: "off"}, true)
	if a.actionAllowed(rec, "to_simplified") || a.actionAllowed(rec, "to_traditional") {
		t.Fatal("标注为 off 时不该做简繁转换")
	}
	a = autoRunFor(map[string]any{}, core.LyricWriteOptions{Zh: "t2s"}, true)
	if !a.actionAllowed(rec, "to_simplified") || a.actionAllowed(rec, "to_traditional") {
		t.Fatal("t2s 只应放行繁转简")
	}
	a = autoRunFor(map[string]any{}, core.LyricWriteOptions{Zh: "s2t"}, true)
	if !a.actionAllowed(rec, "to_traditional") || a.actionAllowed(rec, "to_simplified") {
		t.Fatal("s2t 只应放行简转繁")
	}

	// 双语：选「标准(std)」表示按标准形态整理，不做合并。
	a = autoRunFor(map[string]any{}, core.LyricWriteOptions{Bi: "std"}, true)
	if a.actionAllowed(rec, "merge_bilingual") {
		t.Fatal("标准模式不该合并双语")
	}
	a = autoRunFor(map[string]any{}, core.LyricWriteOptions{Bi: "merge"}, true)
	if !a.actionAllowed(rec, "merge_bilingual") {
		t.Fatal("merge 模式应允许合并双语")
	}

	// 标签：总开关 doTagFix 决定。
	a = autoRunFor(map[string]any{}, core.LyricWriteOptions{}, false)
	if a.actionAllowed(rec, "fix_tags") {
		t.Fatal("关掉标签修复时不该改标签")
	}
}

func TestActionAllowedNeverRenamesOwnedTracks(t *testing.T) {
	rec := model.Track{Path: "/music/a/b.flac"}
	cfg := map[string]any{"rename_audio_with_lrc": true}

	// 开关打开、非自动落位：允许改名。
	a := autoRunFor(cfg, core.LyricWriteOptions{}, true)
	if !a.actionAllowed(rec, "rename_audio") {
		t.Fatal("开关打开且非归属曲目时应允许改名")
	}

	// 开关关闭：不允许。
	a = autoRunFor(map[string]any{}, core.LyricWriteOptions{}, true)
	if a.actionAllowed(rec, "rename_audio") {
		t.Fatal("未开开关时不该自动改名")
	}

	// 自动整理落位的曲目：即使开关打开也不改名。文件名是按标签算出来的，
	// 自动改名会让目录口径和文件名口径分裂。
	// 归属表按 filepath.Clean 后的路径存（生产侧就是这么建的），这里同样处理。
	a = autoRunFor(cfg, core.LyricWriteOptions{}, true)
	a.ownedPaths = map[string]bool{filepath.Clean(rec.Path): true}
	if a.actionAllowed(rec, "rename_audio") {
		t.Fatal("自动落位的曲目不该由自动流程改名")
	}

	// 归属表不可用（读取失败）时同样一票否决。
	a = autoRunFor(cfg, core.LyricWriteOptions{}, true)
	a.ownedErr = errors.New("owned list unavailable")
	if a.actionAllowed(rec, "rename_audio") {
		t.Fatal("归属表读取失败时应保守不改名")
	}
	// 其它动作不受归属影响。
	if !a.actionAllowed(rec, "fix_lrc_meta") {
		t.Fatal("归属表失败不该连带禁掉其它动作")
	}
}
