package fix_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// 标记后重新扫描：标记要保留，且被标记抑制的提示不能再冒出来。
// 用一个真实的 .lrc 让 fileSig 稳定，模拟 scan.InspectTrack 重算 + applyManual 恢复标记。
func TestFlagSurvivesRescan(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	cfg := store.LoadConfig()
	cfg["music_dirs"] = []string{dir}
	if err := store.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if !store.WaitDirCheckIdle(5 * time.Second) {
			t.Errorf("后台目录探测未在 5s 内收敛")
		}
	})
	lrc := filepath.Join(dir, "song.lrc")
	lrcText := "[00:00.10]第一句\n[00:02.00]第二句\n"
	if err := os.WriteFile(lrc, []byte(lrcText), 0o644); err != nil {
		t.Fatal(err)
	}

	for _, flag := range []string{"perfect", "instrumental"} {
		t.Run(flag, func(t *testing.T) {
			// 标记前：记录带一个歌词类提示 + 标记状态。
			rec := map[string]any{
				"id": "song", "path": filepath.Join(dir, "song.flac"), "title": "song",
				"lrc_path": lrc,
				"issues": []interface{}{
					map[string]any{"code": "lyric_missing", "level": "high", "fix": "download_lyric"},
				},
				"status": "bad",
			}
			if ok, _, msg, _ := testSetFlag(rec, flag, true, false); !ok {
				t.Fatalf("标记 %s 失败：%s", flag, msg)
			}
			if len(scan.IssueList(codec.TrackFromObj(rec))) != 0 {
				t.Fatalf("标记 %s 后应无提示，实际 %+v", flag, scan.IssueList(codec.TrackFromObj(rec)))
			}
			manual := testManualOf(rec)

			// 重新扫描：scan.InspectTrack 重算（fresh 会重新生成 issues），再 applyManual 恢复标记。
			// 用一个会重新报 lyric_missing 的 fresh 记录模拟扫描重算的结果。
			fresh := map[string]any{
				"id": "song", "path": filepath.Join(dir, "song.flac"), "title": "song",
				"lrc_path": lrc,
				"issues": []interface{}{
					map[string]any{"code": "lyric_missing", "level": "high", "fix": "download_lyric"},
				},
				"status": "bad",
			}
			out := testApplyManual(fresh, manual, nil)

			// 模拟扫描末尾的离线判重：在 applyManual 之后才 scan.AddIssue（这正是
			// scan.ScanLibrary 里 scan.DuplicateLyrics 做的事），提示会重新冒出来。
			outTrack := codec.TrackFromObj(out)
			scan.AddIssue(&outTrack, "lrc_wrong", "medium", "与别的曲目歌词重复", "replace_lyric", model.NoteParams{"reason": "duplicate"})
			out = codec.Obj(outTrack)

			// 写库前统一再压一次标记（ScanLibrary 新增的收尾过滤）。
			out = testApplyManual(out, testManualOf(out), nil)

			// 标记必须仍在。
			if flag == "perfect" && out["perfect"] != true {
				t.Fatal("重新扫描后「已处理」标记丢失")
			}
			if flag == "instrumental" && out["instrumental"] != true {
				t.Fatal("重新扫描后「纯音乐」标记丢失")
			}
			// 被标记抑制的提示不能再出现。
			for _, i := range scan.IssueList(codec.TrackFromObj(out)) {
				switch i.Code {
				case "lyric_missing", "lrc_wrong":
					t.Fatalf("重新扫描后标记 %s 的提示又出现了：%+v", flag, scan.IssueList(codec.TrackFromObj(out)))
				}
			}
		})
	}
}

func TestApplyManualExpiredFlagClearsTimestampAndUnlocks(t *testing.T) {
	dir := t.TempDir()
	lrc := filepath.Join(dir, "song.lrc")
	if err := os.WriteFile(lrc, []byte("[00:01.00]新歌词\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"perfect", "notbilingual"} {
		t.Run(name, func(t *testing.T) {
			rec := map[string]any{
				"path": filepath.Join(dir, "song.flac"), "lrc_path": lrc,
				"manual": map[string]any{name: true, name + "_sig": "stale", name + "_at": int64(123)},
				"issues": []map[string]any{},
			}
			testApplyManual(rec, testManualOf(rec), nil)
			if testLyricLocked(rec) {
				t.Fatal("标记签名失效后不应继续锁定歌词")
			}
			if _, ok := testManualOf(rec)[name+"_at"]; ok {
				t.Fatalf("失效标记的时间戳 %s_at 未清除", name)
			}
		})
	}
}
