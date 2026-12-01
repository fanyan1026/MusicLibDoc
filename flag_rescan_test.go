package main

import (
	"os"
	"path/filepath"
	"testing"
)

// 标记后重新扫描：标记要保留，且被标记抑制的提示不能再冒出来。
// 用一个真实的 .lrc 让 fileSig 稳定，模拟 inspectTrack 重算 + applyManual 恢复标记。
func TestFlagSurvivesRescan(t *testing.T) {
	dir := t.TempDir()
	lrc := filepath.Join(dir, "song.lrc")
	lrcText := "[00:00.10]第一句\n[00:02.00]第二句\n"
	if err := os.WriteFile(lrc, []byte(lrcText), 0o644); err != nil {
		t.Fatal(err)
	}

	for _, flag := range []string{"perfect", "instrumental"} {
		t.Run(flag, func(t *testing.T) {
			// 标记前：记录带一个歌词类提示 + 标记状态。
			rec := Obj{
				"id": "song", "path": filepath.Join(dir, "song.flac"), "title": "song",
				"lrc_path": lrc,
				"issues": []interface{}{
					Obj{"code": "lyric_missing", "level": "high", "fix": "download_lyric"},
				},
				"status": "bad",
			}
			if ok, msg := setFlag(rec, flag, true, false); !ok {
				t.Fatalf("标记 %s 失败：%s", flag, msg)
			}
			if len(issueList(rec)) != 0 {
				t.Fatalf("标记 %s 后应无提示，实际 %+v", flag, issueList(rec))
			}
			manual := manualOf(rec)

			// 重新扫描：inspectTrack 重算（fresh 会重新生成 issues），再 applyManual 恢复标记。
			// 用一个会重新报 lyric_missing 的 fresh 记录模拟扫描重算的结果。
			fresh := Obj{
				"id": "song", "path": filepath.Join(dir, "song.flac"), "title": "song",
				"lrc_path": lrc,
				"issues": []interface{}{
					Obj{"code": "lyric_missing", "level": "high", "fix": "download_lyric"},
				},
				"status": "bad",
			}
			out := applyManual(fresh, manual, nil)

			// 模拟扫描末尾的离线判重：在 applyManual 之后才 addIssue（这正是
			// scan_library 里 duplicateLyrics 做的事），提示会重新冒出来。
			addIssue(out, "lrc_wrong", "medium", "与别的曲目歌词重复", "replace_lyric", Obj{"reason": "duplicate"})

			// 写库前统一再压一次标记（scan_library 新增的收尾过滤）。
			out = applyManual(out, manualOf(out), nil)

			// 标记必须仍在。
			if flag == "perfect" && out["perfect"] != true {
				t.Fatal("重新扫描后「已处理」标记丢失")
			}
			if flag == "instrumental" && out["instrumental"] != true {
				t.Fatal("重新扫描后「纯音乐」标记丢失")
			}
			// 被标记抑制的提示不能再出现。
			for _, i := range issueList(out) {
				switch str(i["code"]) {
				case "lyric_missing", "lrc_wrong":
					t.Fatalf("重新扫描后标记 %s 的提示又出现了：%+v", flag, issueList(out))
				}
			}
		})
	}
}
