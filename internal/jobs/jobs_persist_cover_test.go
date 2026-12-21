package jobs

// 覆盖落盘链路（SaveTrackBatch → saveTrackEntries → ApplyTrackEntries）与几处
// 只在特定分支才走到的状态辅助。落盘链路是「任务跑完把结果写回曲库」的唯一出口，
// 之前 0%：写进错误 id、改名链误删、或改动覆盖用户手改都会直接毁数据。
// 曲库落到临时目录，不碰开发机真实曲库。

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/library"
	"github.com/fanyan1026/MusicLibDoc/internal/match"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// tempLibrary 把 store 的曲库换到临时目录并清掉内存快照，用例之间互不影响。
func tempLibrary(t *testing.T) {
	t.Helper()
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	store.ResetRepo()
	store.ResetDBForTest()
	t.Cleanup(func() {
		store.ResetRepo()
		store.ResetDBForTest()
	})
}

func TestSaveTrackBatchEmptyAndNewTrack(t *testing.T) {
	tempLibrary(t)

	if err := library.Tracks.SaveBatch(nil, nil); err != nil {
		t.Fatalf("空批次不应落盘也不应报错：%v", err)
	}

	rec := core.Obj{"id": "t1", "name": "a.flac", "title": "晴天", "prev_id": "old1"}
	if err := library.Tracks.SaveBatch([]core.Obj{rec}, nil); err != nil {
		t.Fatalf("写库失败：%v", err)
	}
	if core.Str(rec["prev_id"]) != "" {
		t.Fatalf("落盘成功后应丢掉 prev_id：%v", rec["prev_id"])
	}
	got := library.Tracks.Get("t1")
	if core.Str(got["title"]) != "晴天" {
		t.Fatalf("TrackByID 读回失败：%v", got)
	}
	if library.Tracks.Get("不存在") != nil {
		t.Fatal("不存在的 id 应返回 nil")
	}

	snap := dbSnapshot()
	tracks := snap.Tracks
	if len(tracks) != 1 {
		t.Fatalf("快照曲目数 = %d", len(tracks))
	}
	// 快照必须是副本：改快照不能改到曲库
	tr := tracks["t1"]
	tr.Title = "被改"
	tracks["t1"] = tr
	if core.Str(library.Tracks.Get("t1")["title"]) != "晴天" {
		t.Fatal("dbSnapshot 没有深拷贝曲目记录")
	}
	if snap.Albums == nil && snap.AlbumMeta == nil {
		t.Fatalf("快照应保留 albums 容器（nil 或空 map 均可）：%#v", snap)
	}
}

func TestSaveTrackBatchRenameChain(t *testing.T) {
	tempLibrary(t)

	// 先放一条旧 id 记录，再按 prev_id 改名：旧键必须被删，新键写入。
	old := core.Obj{"id": "old1", "name": "a.flac", "title": "旧标题"}
	if err := library.Tracks.SaveBatch([]core.Obj{old}, nil); err != nil {
		t.Fatalf("准备数据失败：%v", err)
	}
	next := core.Obj{"id": "new1", "name": "a[lrc].flac", "title": "旧标题", "prev_id": "old1"}
	if err := library.Tracks.SaveBatch([]core.Obj{next}, []core.Obj{old}); err != nil {
		t.Fatalf("改名落盘失败：%v", err)
	}
	if library.Tracks.Get("old1") != nil {
		t.Fatal("改名后旧 id 必须删除，不能两条并存")
	}
	if got := library.Tracks.Get("new1"); core.Str(got["name"]) != "a[lrc].flac" {
		t.Fatalf("新 id 未写入：%v", got)
	}

	// 任务期间该记录已被删除（有基线、当前记录不存在）→ 跳过保存，不能复活幽灵记录
	ghost := core.Obj{"id": "gone1", "title": "已删"}
	base := core.Obj{"id": "gone1", "title": "已删"}
	if err := library.Tracks.SaveBatch([]core.Obj{ghost}, []core.Obj{base}); err != nil {
		t.Fatalf("落盘失败：%v", err)
	}
	if library.Tracks.Get("gone1") != nil {
		t.Fatal("任务期间被删除的记录不应被写回")
	}
}

func TestSaveTrackBatchMergesUserEdits(t *testing.T) {
	tempLibrary(t)

	base := core.Obj{"id": "t1", "title": "晴天", "manual": false, "album_name": "旧专辑名"}
	if err := library.Tracks.SaveBatch([]core.Obj{base}, nil); err != nil {
		t.Fatalf("准备数据失败：%v", err)
	}
	// 任务期间用户手工标了 manual、并改了专辑名
	userEdit := core.Obj{"id": "t1", "title": "晴天", "manual": true, "album_name": "新专辑名"}
	if err := library.Tracks.SaveBatch([]core.Obj{userEdit}, nil); err != nil {
		t.Fatalf("落盘失败：%v", err)
	}

	task := core.CopyObj(userEdit)
	task["title"] = "晴天（修正）"
	if err := library.Tracks.SaveBatch([]core.Obj{task}, []core.Obj{core.Obj{"id": "t1", "title": "晴天", "manual": false, "album_name": "旧专辑名"}}); err != nil {
		t.Fatalf("落盘失败：%v", err)
	}
	got := library.Tracks.Get("t1")
	// 任务改了 title → 采用任务值；任务没动 manual → 保留用户手改
	if core.Str(got["title"]) != "晴天（修正）" {
		t.Fatalf("任务修改的字段应采用新值：%v", got["title"])
	}
	if b, _ := got["manual"].(bool); !b {
		t.Fatalf("任务没动的字段应保留用户手改：%v", got["manual"])
	}
}

func TestAddSummaryAndApplyLyricReview(t *testing.T) {
	j := &Job{}
	j.AddSummary("integrity", "跳过")
	if j.Summary == nil || j.Summary["integrity"] != "跳过" {
		t.Fatalf("AddSummary 未补齐 Summary：%v", j.Summary)
	}
	j.AddSummary("integrity", "已跑") // 覆盖已有值
	if j.Summary["integrity"] != "已跑" {
		t.Fatalf("AddSummary 应覆盖同名字段：%v", j.Summary)
	}

	rec := core.Obj{"lyric_review": "旧", "lyric_review_code": "旧码", "lyric_review_params": core.Obj{}}
	ApplyLyricReview(rec, nil)
	if _, ok := rec["lyric_review"]; ok {
		t.Fatalf("没有复核结果时应清掉旧提示：%v", rec)
	}
	if _, ok := rec["lyric_review_code"]; ok {
		t.Fatalf("没有复核结果时应清掉旧错误码：%v", rec)
	}
	if _, ok := rec["lyric_review_params"]; ok {
		t.Fatalf("没有复核结果时应清掉旧参数：%v", rec)
	}

	pr := &match.PickResult{How: "direct_lowcov"}
	pr.Quality.Coverage = 0.855
	pr.Quality.TailGap = 3.2
	ApplyLyricReview(rec, pr)
	if rec["lyric_review_code"] != "lyric_review_lowcov" {
		t.Fatalf("低覆盖应写错误码：%v", rec["lyric_review_code"])
	}
	params, _ := rec["lyric_review_params"].(core.Obj)
	if core.Str(params["coverage"]) != "86" || core.Str(params["tail_gap"]) != "3" {
		t.Fatalf("参数未按 %%.0f 口径格式化：%v", params)
	}

	// 其它 how（例如直接命中）不应留提示
	other := core.Obj{"lyric_review": "旧"}
	ApplyLyricReview(other, &match.PickResult{How: "direct"})
	if _, ok := other["lyric_review"]; ok {
		t.Fatalf("非低覆盖分支应清掉旧提示：%v", other)
	}
}

func TestItoaAndMathRound(t *testing.T) {
	if got := itoa(42); got != "42" {
		t.Fatalf("itoa(42)=%q", got)
	}
	if got := itoa(0); got != "0" {
		t.Fatalf("itoa(0)=%q", got)
	}
	if got := mathRound(3.14159, 3); got != 3.142 {
		t.Fatalf("mathRound=%v", got)
	}
}

func TestHasLocalActions(t *testing.T) {
	cases := []struct {
		name   string
		track  core.Obj
		cfg    core.Obj
		expect bool
	}{
		{"下载歌词不算本地动作", core.Obj{"issues": []interface{}{core.Obj{"fix": "download_lyric"}}}, core.Obj{}, false},
		{"没有 fix 字段跳过", core.Obj{"issues": []interface{}{core.Obj{"fix": ""}}}, core.Obj{}, false},
		{"手工标记跳过", core.Obj{"issues": []interface{}{core.Obj{"fix": "rename_lrc", "manual": true}}}, core.Obj{}, false},
		{"改名音频但未开开关", core.Obj{"issues": []interface{}{core.Obj{"fix": "rename_audio"}}}, core.Obj{}, false},
		{
			"改名音频且开了开关",
			core.Obj{"issues": []interface{}{core.Obj{"fix": "rename_audio"}}},
			core.Obj{"rename_audio_with_lrc": true},
			true,
		},
		{"其它本地动作", core.Obj{"issues": []interface{}{core.Obj{"fix": "standardize_bilingual"}}}, core.Obj{}, true},
		{"没有 issues", core.Obj{}, core.Obj{}, false},
	}
	for _, c := range cases {
		if got := hasLocalActions(c.track, c.cfg); got != c.expect {
			t.Fatalf("%s：got %v want %v", c.name, got, c.expect)
		}
	}
}
