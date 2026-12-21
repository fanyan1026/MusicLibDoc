package fix_test

import (
	"github.com/fanyan1026/MusicLibDoc/internal/core"

	"encoding/json"
	"github.com/fanyan1026/MusicLibDoc/internal/fix"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"strings"
	"testing"
)

// 标记纯音乐/已处理会清空 lyrics 类 issue。若清空后 issues 是 nil slice，
// JSON 会序列化成 null，前端 patchLocalTrack 覆盖后 t.issues.length 抛
// 「Cannot read properties of null (reading 'length')」。这里锁定：永远是 []。
func TestFlagNeverLeavesNullIssues(t *testing.T) {
	makeRec := func() core.Obj {
		return core.Obj{
			"id": "x", "path": "/nonexist/song.flac", "title": "song",
			"lrc_path": "/nonexist/song.lrc",
			"issues": []interface{}{
				core.Obj{"code": "lyric_missing", "level": "high", "fix": "download_lyric"},
			},
			"status": "bad",
		}
	}

	// 标记纯音乐：唯一的歌词类 issue 被清掉，issues 必须仍是 []
	rec := makeRec()
	if ok, _, _, _ := fix.SetFlag(rec, "instrumental", true, true); !ok {
		t.Fatal("标记纯音乐应成功")
	}
	assertIssuesArray(t, rec, "标记纯音乐")

	// 标记已处理：scan.SetIssues(rec, []core.Obj{}) 路径
	rec = makeRec()
	if ok, _, _, _ := fix.SetFlag(rec, "perfect", true, true); !ok {
		t.Fatal("标记已处理应成功")
	}
	assertIssuesArray(t, rec, "标记已处理")

	// scan.SetIssues 传 nil 必须归一为 []
	rec = core.Obj{}
	scan.SetIssues(rec, nil)
	assertIssuesArray(t, rec, "scan.SetIssues(nil)")

	// scan.DropIssue 把唯一 issue 删光也不能留 null
	rec = makeRec()
	scan.DropIssue(rec, "lyric_missing")
	assertIssuesArray(t, rec, "scan.DropIssue 清空")
}

func assertIssuesArray(t *testing.T, rec core.Obj, scene string) {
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
	rec := core.Obj{
		"id": "legacy", "path": "/nonexist/song.flac", "title": "song",
		"lrc_path": "/nonexist/song.lrc",
		"issues":   nil, // 模拟从 JSON null 解出来的脏数据
		"status":   "ok",
	}
	// 模拟两个 flag handler 里的归一动作
	scan.SetIssues(rec, scan.IssueList(rec))
	assertIssuesArray(t, rec, "历史 null 归一")

	// 归一后再取消标记（instrumental=false 分支不碰 issues），仍须是 []
	rec["instrumental"] = true
	rec["flags_at"] = int64(0)
	if ok, _, _, _ := fix.SetFlag(rec, "instrumental", false, true); !ok {
		t.Fatal("取消纯音乐应成功")
	}
	scan.SetIssues(rec, scan.IssueList(rec))
	assertIssuesArray(t, rec, "取消标记后")
}
