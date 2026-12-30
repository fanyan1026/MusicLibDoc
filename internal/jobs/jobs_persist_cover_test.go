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
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
	"github.com/fanyan1026/MusicLibDoc/internal/model/state"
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

func saveTestTrackObjs(recs, bases []map[string]any) error {
	return library.Tracks.SaveTracks(codec.TracksFromObj(recs), codec.TracksFromObj(bases))
}

func trackObjByID(id string) map[string]any {
	tr, ok := library.Tracks.GetTrack(id)
	if !ok {
		return nil
	}
	return codec.Obj(tr)
}

func TestSaveTrackBatchEmptyAndNewTrack(t *testing.T) {
	tempLibrary(t)

	if err := saveTestTrackObjs(nil, nil); err != nil {
		t.Fatalf("空批次不应落盘也不应报错：%v", err)
	}

	rec := map[string]any{"id": "t1", "name": "a.flac", "title": "晴天", "prev_id": "old1"}
	if err := saveTestTrackObjs([]map[string]any{rec}, nil); err != nil {
		t.Fatalf("写库失败：%v", err)
	}
	got := trackObjByID("t1")
	if _, ok := got["prev_id"]; ok {
		t.Fatalf("落盘记录不应保留 prev_id：%v", got["prev_id"])
	}
	if core.Str(got["title"]) != "晴天" {
		t.Fatalf("TrackByID 读回失败：%v", got)
	}
	if trackObjByID("不存在") != nil {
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
	if core.Str(trackObjByID("t1")["title"]) != "晴天" {
		t.Fatal("dbSnapshot 没有深拷贝曲目记录")
	}
	if snap.Albums == nil && snap.AlbumMeta == nil {
		t.Fatalf("快照应保留 albums 容器（nil 或空 map 均可）：%#v", snap)
	}
}

func TestSaveTrackBatchRenameChain(t *testing.T) {
	tempLibrary(t)

	// 先放一条旧 id 记录，再按 prev_id 改名：旧键必须被删，新键写入。
	old := map[string]any{"id": "old1", "name": "a.flac", "title": "旧标题"}
	if err := saveTestTrackObjs([]map[string]any{old}, nil); err != nil {
		t.Fatalf("准备数据失败：%v", err)
	}
	next := map[string]any{"id": "new1", "name": "a[lrc].flac", "title": "旧标题", "prev_id": "old1"}
	if err := saveTestTrackObjs([]map[string]any{next}, []map[string]any{old}); err != nil {
		t.Fatalf("改名落盘失败：%v", err)
	}
	if trackObjByID("old1") != nil {
		t.Fatal("改名后旧 id 必须删除，不能两条并存")
	}
	if got := trackObjByID("new1"); core.Str(got["name"]) != "a[lrc].flac" {
		t.Fatalf("新 id 未写入：%v", got)
	}

	// 任务期间该记录已被删除（有基线、当前记录不存在）→ 跳过保存，不能复活幽灵记录
	ghost := map[string]any{"id": "gone1", "title": "已删"}
	base := map[string]any{"id": "gone1", "title": "已删"}
	if err := saveTestTrackObjs([]map[string]any{ghost}, []map[string]any{base}); err != nil {
		t.Fatalf("落盘失败：%v", err)
	}
	if trackObjByID("gone1") != nil {
		t.Fatal("任务期间被删除的记录不应被写回")
	}
}

func TestSaveTrackBatchMergesUserEdits(t *testing.T) {
	tempLibrary(t)

	base := map[string]any{"id": "t1", "title": "晴天", "manual": false, "album_name": "旧专辑名"}
	if err := saveTestTrackObjs([]map[string]any{base}, nil); err != nil {
		t.Fatalf("准备数据失败：%v", err)
	}
	// 任务期间用户手工标了 manual、并改了专辑名
	userEdit := map[string]any{"id": "t1", "title": "晴天", "manual": true, "album_name": "新专辑名"}
	if err := saveTestTrackObjs([]map[string]any{userEdit}, nil); err != nil {
		t.Fatalf("落盘失败：%v", err)
	}

	task := core.CopyObj(userEdit)
	task["title"] = "晴天（修正）"
	if err := saveTestTrackObjs([]map[string]any{task}, []map[string]any{map[string]any{"id": "t1", "title": "晴天", "manual": false, "album_name": "旧专辑名"}}); err != nil {
		t.Fatalf("落盘失败：%v", err)
	}
	got := trackObjByID("t1")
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

	rec := codec.TrackFromObj(map[string]any{"lyric_review": "旧", "lyric_review_code": "旧码", "lyric_review_params": map[string]any{}})
	rec = ApplyLyricReview(rec, nil)
	recObj := codec.Obj(rec)
	if _, ok := recObj["lyric_review"]; ok {
		t.Fatalf("没有复核结果时应清掉旧提示：%v", recObj)
	}
	if _, ok := recObj["lyric_review_code"]; ok {
		t.Fatalf("没有复核结果时应清掉旧错误码：%v", recObj)
	}
	if _, ok := recObj["lyric_review_params"]; ok {
		t.Fatalf("没有复核结果时应清掉旧参数：%v", recObj)
	}

	pr := &match.PickResult{How: "direct_lowcov"}
	pr.Quality.Coverage = 0.855
	pr.Quality.TailGap = 3.2
	rec = ApplyLyricReview(rec, pr)
	recObj = codec.Obj(rec)
	if recObj["lyric_review_code"] != "lyric_review_lowcov" {
		t.Fatalf("低覆盖应写错误码：%v", recObj["lyric_review_code"])
	}
	params, ok := recObj["lyric_review_params"].(lyricReviewParams)
	if !ok || params.Coverage != "86" || params.TailGap != "3" {
		t.Fatalf("参数未按 %%.0f 口径格式化：%v", recObj["lyric_review_params"])
	}

	// 其它 how（例如直接命中）不应留提示
	other := codec.Obj(ApplyLyricReview(codec.TrackFromObj(map[string]any{"lyric_review": "旧"}), &match.PickResult{How: "direct"}))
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
		track  model.Track
		rename bool
		expect bool
	}{
		{"下载歌词不算本地动作", model.Track{Scan: state.Scan{Issues: []model.Issue{{Fix: "download_lyric"}}}}, false, false},
		{"没有 fix 字段跳过", model.Track{Scan: state.Scan{Issues: []model.Issue{{Fix: ""}}}}, false, false},
		{"手工标记跳过", model.Track{Scan: state.Scan{Issues: []model.Issue{{Fix: "rename_lrc", Extra: map[string]any{"manual": true}}}}}, false, false},
		{"改名音频但未开开关", model.Track{Scan: state.Scan{Issues: []model.Issue{{Fix: "rename_audio"}}}}, false, false},
		{
			"改名音频且开了开关",
			model.Track{Scan: state.Scan{Issues: []model.Issue{{Fix: "rename_audio"}}}},
			true,
			true,
		},
		{"其它本地动作", model.Track{Scan: state.Scan{Issues: []model.Issue{{Fix: "standardize_bilingual"}}}}, false, true},
		{"没有 issues", model.Track{}, false, false},
	}
	for _, c := range cases {
		if got := hasLocalActions(c.track, c.rename); got != c.expect {
			t.Fatalf("%s：got %v want %v", c.name, got, c.expect)
		}
	}
}
