package jobs

import (
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func setupAutoScrapeEnv(t *testing.T) {
	t.Helper()
	old, had := os.LookupEnv("TRIM_PKGVAR")
	if err := os.Setenv("TRIM_PKGVAR", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	store.InitPathsForTest()
	t.Cleanup(func() {
		if had {
			_ = os.Setenv("TRIM_PKGVAR", old)
		} else {
			_ = os.Unsetenv("TRIM_PKGVAR")
		}
		store.InitPathsForTest()
	})
}

// 签名变了但本身没问题（已有歌词、无 issue）的曲目只记基线，不进联网队列。
func TestAutoScrapePickChangedButHealthy(t *testing.T) {
	healthy := map[string]any{"sig": "s2", "auto_sig": "s1", "path": "/m/a.flac",
		"lrc_path": "/m/a.lrc", "status": "ok", "issues": []interface{}{}}
	missing := map[string]any{"sig": "s3", "auto_sig": "", "path": "/m/b.flac", "status": "ok"}
	unchanged := map[string]any{"sig": "s5", "auto_sig": "s5", "path": "/m/c.flac"}
	tracks := map[string]any{"a": healthy, "b": missing, "c": unchanged}

	candidates, markSeen := autoScrapePickModels(testTrackModels(tracks), 10)
	if !reflect.DeepEqual(candidates, []string{"b"}) {
		t.Fatalf("只有真缺歌词的应进候选：%v", candidates)
	}
	if !reflect.DeepEqual(markSeen, []string{"a"}) {
		t.Fatalf("无问题的变更曲目应只记基线：%v", markSeen)
	}
}

// 候选顺序必须稳定（按路径），且 batch 截断取前 batch 首。
func TestAutoScrapePickOrderAndBatch(t *testing.T) {
	mk := func(path string) map[string]any {
		return map[string]any{"sig": "s1", "path": path, "status": "ok"}
	}
	tracks := map[string]any{
		"z": mk("/m/z.flac"), "a": mk("/m/a.flac"), "m": mk("/m/m.flac"),
		"x": mk("/m/x.flac"), "b": mk("/m/b.flac"),
	}
	first, _ := autoScrapePickModels(testTrackModels(tracks), 3)
	for i := 0; i < 5; i++ {
		again, _ := autoScrapePickModels(testTrackModels(tracks), 3)
		if !reflect.DeepEqual(first, again) {
			t.Fatalf("候选顺序不稳定：%v vs %v", first, again)
		}
	}
	// 路径按字典序：/m/a.flac, /m/b.flac, /m/m.flac
	if !reflect.DeepEqual(first, []string{"a", "b", "m"}) {
		t.Fatalf("应按路径排序取前 3 首：%v", first)
	}
}

func TestAutoDoneIDs(t *testing.T) {
	j := &Job{Started: time.Now(), Summary: map[string]any{
		"scope_ids": []interface{}{"a", "b", "c"},
		"done_ids":  []interface{}{"a"},
	}}
	if got := autoDoneIDs(j); !reflect.DeepEqual(got, []string{"a"}) {
		t.Fatalf("done_ids 解析错误：%v", got)
	}
	if got := completedAutoIDs(j, []string{"fallback"}); !reflect.DeepEqual(got, []string{"a", "b", "c"}) {
		t.Fatalf("记账仍应拿到「试过」集合：%v", got)
	}
	if got := autoDoneIDs(nil); got != nil {
		t.Fatalf("无任务应返回 nil：%v", got)
	}
}

// 同一状态 30 秒内重复上报不再落盘（last_run 不变）。
func TestSetAutoScrapeStateThrottled(t *testing.T) {
	setupAutoScrapeEnv(t)
	SetAutoScrapeState("none", "没有新增、变更或待处理曲目")
	a, _ := store.LoadConfig()["auto_scrape"].(map[string]any)
	firstRun := int64(core.NumOr(a["last_run"], 0))

	time.Sleep(1100 * time.Millisecond)
	SetAutoScrapeState("none", "没有新增、变更或待处理曲目")
	a, _ = store.LoadConfig()["auto_scrape"].(map[string]any)
	if got := int64(core.NumOr(a["last_run"], 0)); got != firstRun {
		t.Fatalf("重复状态不该再落盘：last_run %d → %d", firstRun, got)
	}

	// 状态变了必须立刻落盘。
	SetAutoScrapeState("error", "测试")
	a, _ = store.LoadConfig()["auto_scrape"].(map[string]any)
	if core.Str(a["last_status"]) != "error" {
		t.Fatalf("状态变化应落盘：%v", a["last_status"])
	}
	if got := int64(core.NumOr(a["last_run"], 0)); got <= firstRun {
		t.Fatalf("状态变化应刷新 last_run：%d", got)
	}
}

// 状态摘要的逐段 code/params 要落盘；下一轮没有结构化段时必须清掉旧段，
// 否则设置页会把上一轮的失败摘要一直显示到本轮完成之后。
func TestSetAutoScrapeStateParts(t *testing.T) {
	setupAutoScrapeEnv(t)
	msg := "完成 3 首，其余仍待处理"
	setAutoScrapeState("done", msg, autoStatePart("auto_done_partial", msg, map[string]any{"n": 3}))

	a, _ := store.LoadConfig()["auto_scrape"].(map[string]any)
	list := core.AsList(a["last_summary_parts"])
	if len(list) != 1 {
		t.Fatalf("应落盘一段摘要：%v", a["last_summary_parts"])
	}
	part, _ := list[0].(map[string]any)
	if core.Str(part["code"]) != "auto_done_partial" || core.Str(part["message"]) != msg {
		t.Fatalf("段内容不对：%v", part)
	}
	params, _ := part["params"].(map[string]any)
	if int(core.NumOr(params["n"], 0)) != 3 {
		t.Fatalf("段参数不对：%v", part["params"])
	}

	SetAutoScrapeState("none", "没有新增、变更或待处理曲目")
	a, _ = store.LoadConfig()["auto_scrape"].(map[string]any)
	if v, ok := a["last_summary_parts"]; ok {
		t.Fatalf("无段时不应保留上一轮的 last_summary_parts：%v", v)
	}
}

func testTrackModels(tracks map[string]any) []model.Track {
	out := make([]model.Track, 0, len(tracks))
	for id, raw := range tracks {
		rec, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		t := codec.TrackFromObj(rec)
		if t.ID == "" {
			t.ID = id
		}
		out = append(out, t)
	}
	return out
}
