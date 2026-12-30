package fix_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
)

// 标记纯音乐/已处理会清空 lyrics 类 issue。若清空后 issues 是 nil slice，
// JSON 会序列化成 null，前端 patchLocalTrack 覆盖后 t.issues.length 抛
// 「Cannot read properties of null (reading 'length')」。这里锁定：永远是 []。
func TestFlagNeverLeavesNullIssues(t *testing.T) {
	lrc := filepath.Join(t.TempDir(), "song.lrc")
	if err := os.WriteFile(lrc, []byte("[00:01.00]第一句\n[00:03.00]第二句"), 0o644); err != nil {
		t.Fatal(err)
	}
	makeRec := func() map[string]any {
		return map[string]any{
			"id": "x", "path": filepath.Join(t.TempDir(), "song.flac"), "title": "song",
			"lrc_path": lrc,
			"issues": []interface{}{
				map[string]any{"code": "lyric_missing", "level": "high", "fix": "download_lyric"},
			},
			"status": "bad",
		}
	}

	// 标记纯音乐：唯一的歌词类 issue 被清掉，issues 必须仍是 []
	rec := makeRec()
	if ok, _, _, _ := testSetFlag(rec, "instrumental", true, true); !ok {
		t.Fatal("标记纯音乐应成功")
	}
	assertIssuesArray(t, rec, "标记纯音乐")

	// 标记已处理：scan.SetIssues(rec, []map[string]any{}) 路径
	rec = makeRec()
	if ok, _, _, _ := testSetFlag(rec, "perfect", true, true); !ok {
		t.Fatal("标记已处理应成功")
	}
	assertIssuesArray(t, rec, "标记已处理")

	// scan.SetIssues 传 nil 必须归一为 []
	rec = map[string]any{}
	tr := codec.TrackFromObj(rec)
	scan.SetIssues(&tr, nil)
	rec = codec.Obj(tr)
	assertIssuesArray(t, rec, "scan.SetIssues(nil)")

	// scan.DropIssue 把唯一 issue 删光也不能留 null
	rec = makeRec()
	tr = codec.TrackFromObj(rec)
	scan.DropIssue(&tr, "lyric_missing")
	rec = codec.Obj(tr)
	assertIssuesArray(t, rec, "scan.DropIssue 清空")
}

func assertIssuesArray(t *testing.T, rec map[string]any, scene string) {
	t.Helper()
	b, err := json.Marshal(rec["issues"])
	if err != nil {
		t.Fatalf("%s: issues 序列化失败: %v", scene, err)
	}
	got := strings.TrimSpace(string(b))
	if got == "null" || !strings.HasPrefix(got, "[") {
		t.Fatalf("%s: issues 必须是数组，实际 %s", scene, got)
	}
}

// 历史脏数据：库里 issues 存成 JSON null（解码后是 nil interface）。
// 标记/取消入口用 scan.SetIssues(rec, scan.IssueList(rec)) 归一，返回前端前必须已是 []。
func TestFlagNormalizesLegacyNullIssues(t *testing.T) {
	rec := map[string]any{
		"id": "legacy", "path": "/nonexist/song.flac", "title": "song",
		"lrc_path": "/nonexist/song.lrc",
		"issues":   nil, // 模拟从 JSON null 解出来的脏数据
		"status":   "ok",
	}
	// 模拟两个 flag handler 里的归一动作
	tr := codec.TrackFromObj(rec)
	scan.SetIssues(&tr, scan.IssueList(tr))
	rec = codec.Obj(tr)
	assertIssuesArray(t, rec, "历史 null 归一")

	// 归一后再取消标记（instrumental=false 分支不碰 issues），仍须是 []
	rec["instrumental"] = true
	rec["flags_at"] = int64(0)
	if ok, _, _, _ := testSetFlag(rec, "instrumental", false, true); !ok {
		t.Fatal("取消纯音乐应成功")
	}
	tr = codec.TrackFromObj(rec)
	scan.SetIssues(&tr, scan.IssueList(tr))
	rec = codec.Obj(tr)
	assertIssuesArray(t, rec, "取消标记后")
}
