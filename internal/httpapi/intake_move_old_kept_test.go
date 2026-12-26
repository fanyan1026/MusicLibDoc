package httpapi

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/app"
)

// 旧文件保留时不能把旧目录加入补扫，否则残留文件会被重新扫成重复曲目；
// 响应也要明确标出 old_source_kept。旧文件已删除时仍补扫新旧两个目录。
func TestIntakeMoveOldKeptRescanAndResponse(t *testing.T) {
	oldDst := filepath.Join("lib", "旧专辑", "song.flac")
	newDst := filepath.Join("lib", "新专辑", "song.flac")
	kept := app.IntakeMoveResult{
		OldDst: oldDst, Dst: newDst, OldKept: true,
		Outcome: app.OutcomeReply{Status: "placed", Note: "音频已落位，但写入排队超时"},
	}
	dirs := intakeMoveRescanDirs(kept)
	if len(dirs) != 1 || dirs[0] != filepath.Dir(newDst) {
		t.Fatalf("旧文件保留时只应补扫新目录：%v", dirs)
	}
	raw, err := json.Marshal(intakeMovePlacedReply(kept, "/view/new.flac"))
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatal(err)
	}
	if body["old_source_kept"] != true {
		t.Fatalf("响应应带 old_source_kept=true：%s", raw)
	}
	if body["ok"] != true || body["dst"] != "/view/new.flac" {
		t.Fatalf("原有响应字段应保持兼容：%s", raw)
	}

	gone := kept
	gone.OldKept = false
	dirs = intakeMoveRescanDirs(gone)
	if len(dirs) != 2 || dirs[0] != filepath.Dir(oldDst) || dirs[1] != filepath.Dir(newDst) {
		t.Fatalf("旧文件已删除时应补扫新旧两个目录：%v", dirs)
	}
	raw, err = json.Marshal(intakeMovePlacedReply(gone, "/view/new.flac"))
	if err != nil {
		t.Fatal(err)
	}
	body = nil
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatal(err)
	}
	if _, ok := body["old_source_kept"]; ok {
		t.Fatalf("正常落位不应出现 old_source_kept 字段：%s", raw)
	}
}
