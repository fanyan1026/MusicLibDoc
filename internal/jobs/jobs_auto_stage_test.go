package jobs

// 全自动修复阶段的边界：关掉本地修复直接过、预检模式按进入时快照取数、
// 取消时摘要保留已完成计数。

import (
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func TestFixStageSkipsWhenLocalFixOff(t *testing.T) {
	useTempStore(t)
	a := &autoRun{req: AutoRequest{}, cfgSnap: store.ConfigFromObj(nil), doLocalFix: false}
	if !a.fixStage() {
		t.Fatalf("关掉本地修复时应直接进入后续阶段（返回 true）")
	}
}

func TestFixSourceDryRunUsesScopedSnapshot(t *testing.T) {
	useTempStore(t)
	a := &autoRun{
		req: AutoRequest{IDs: []string{"t1", "t3"}}, cfgSnap: store.ConfigFromObj(nil), dryRun: true,
		scoped: true, trackIDs: []string{"t1", "t3"},
		source: []model.Track{{ID: "t1"}, {ID: "t2"}, {ID: "t3"}},
	}
	got := a.fixSource()
	if len(got) != 2 {
		t.Fatalf("预检 + 指定范围应只留范围内的曲目：%d", len(got))
	}
	if got[0].ID != "t1" || got[1].ID != "t3" {
		t.Fatalf("保留的曲目不对：%v", got)
	}
}

func TestFixTargetsSkipsTracksWithoutActions(t *testing.T) {
	useTempStore(t)
	a := &autoRun{req: AutoRequest{}, cfgSnap: store.ConfigFromObj(nil)}
	if targets := a.fixTargets([]model.Track{{ID: "t1"}, {ID: "t2"}}); len(targets) != 0 {
		t.Fatalf("没有可修复动作时不该产出目标：%v", targets)
	}
}

func TestFlushFixEmptyBatchIsNoop(t *testing.T) {
	useTempStore(t)
	a := &autoRun{req: AutoRequest{}, cfgSnap: store.ConfigFromObj(nil)}
	a.flushFix(&fixBatch{})
	if a.fixed != 0 || a.saveFailed != 0 {
		t.Fatalf("空批次不该改计数：fixed=%d saveFailed=%d", a.fixed, a.saveFailed)
	}
}

func TestCancelKeepsCompletedCounts(t *testing.T) {
	useTempStore(t)
	j := newJobC("自动刮削（3 首）", "auto", "auto_scrape_job", map[string]any{"n": 3})
	a := &autoRun{
		req: AutoRequest{}, cfgSnap: store.ConfigFromObj(nil), j: j,
		source: []model.Track{{ID: "t1"}, {ID: "t2"}, {ID: "t3"}},
		got:    2, fixed: 1,
	}
	a.cancel()
	view := j.Snapshot()
	sum := view.Summary
	if sum == nil {
		t.Fatalf("取消后应写入摘要：%v", view)
	}
	if core.NumOr(sum["tracks"], 0) != 3 {
		t.Fatalf("摘要应记录作用域曲目数：%v", sum)
	}
	if core.NumOr(sum["downloaded"], 0) != 2 {
		t.Fatalf("取消不该丢失已完成计数：%v", sum)
	}
}

// 作用域文案与 i18n code 必须成对：前端按 code + 参数本地化，中文只是兜底。
func TestScopeLabelCodesAndCounts(t *testing.T) {
	library := &autoRun{}
	if library.scopeLabel() != "曲库" || library.scopeCode() != "library" || library.scopeN() != 0 {
		t.Fatalf("未限定范围时应报整库：%q %q %d", library.scopeLabel(), library.scopeCode(), library.scopeN())
	}

	tracks := &autoRun{scoped: true, trackIDs: []string{"t1", "t2"}, albumIDs: []string{"a1"}}
	if tracks.scopeLabel() != "选中 2 首" || tracks.scopeCode() != "tracks" || tracks.scopeN() != 2 {
		t.Fatalf("选了曲目应优先按曲目报：%q %q %d", tracks.scopeLabel(), tracks.scopeCode(), tracks.scopeN())
	}

	albums := &autoRun{scoped: true, albumIDs: []string{"a1", "a2", "a3"}}
	if albums.scopeLabel() != "选中 3 张专辑" || albums.scopeCode() != "albums" || albums.scopeN() != 3 {
		t.Fatalf("只选专辑时应按专辑报：%q %q %d", albums.scopeLabel(), albums.scopeCode(), albums.scopeN())
	}
}

// 预检与真跑必须给出不同的收尾文案和 code，前端/日志靠它区分「没写盘」。
func TestDoneMsgAndCode(t *testing.T) {
	dry := &autoRun{dryRun: true, plannedDownload: 4, fixed: 2, formatted: 1}
	if got := dry.doneCode(); got != "auto_all_done_precheck" {
		t.Fatalf("预检的收尾 code 不对：%q", got)
	}
	msg := dry.doneMsg("曲库", 10)
	for _, want := range []string{"曲库", "10 首", "预检可补歌词 4 首", "未写入任何文件"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("预检文案缺少 %q：%q", want, msg)
		}
	}

	real := &autoRun{got: 3, axisGot: 1, fixed: 2, formatted: 1, tagged: 5, covers: 4,
		downloadFailed: 2, saveFailed: 1}
	if got := real.doneCode(); got != "auto_all_done" {
		t.Fatalf("真跑的收尾 code 不对：%q", got)
	}
	msg = real.doneMsg("选中 2 首", 20)
	for _, want := range []string{"新补歌词 3 首", "补时间轴 1 首", "标签 5 首 / 封面 4 首",
		"歌词写入失败 2 首", "曲库保存失败 1 首"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("收尾文案缺少 %q：%q", want, msg)
		}
	}

	// 没失败时不该出现「失败 0 首」这种噪音。
	clean := &autoRun{got: 1}
	if msg := clean.doneMsg("曲库", 1); strings.Contains(msg, "失败") {
		t.Fatalf("没有失败时不该报失败：%q", msg)
	}
}

// finish 要同时写摘要与完成阶段的 code/参数，自动刮削汇报与前端本地化都依赖它。
func TestFinishWritesSummaryAndDoneStage(t *testing.T) {
	useTempStore(t)
	j := newJobC("自动刮削（2 首）", "auto", "auto_scrape_job", map[string]any{"n": 2})
	a := &autoRun{
		j: j, req: AutoRequest{}, cfgSnap: store.ConfigFromObj(nil),
		scoped: true, trackIDs: []string{"t1", "t2"},
		source: []model.Track{{ID: "t1"}, {ID: "t2"}, {ID: "t3"}},
		got:    1, axisGot: 1, saveFailed: 1,
	}
	a.finish()

	view := j.Snapshot()
	if view.Status != "done" {
		t.Fatalf("收尾后状态应为 done：%v", view.Status)
	}
	sum := view.Summary
	if sum == nil {
		t.Fatalf("收尾必须写摘要：%v", view)
	}
	if core.NumOr(sum["tracks"], 0) != 2 {
		t.Fatalf("作用域曲目数应只算范围内的：%v", sum)
	}
	if core.Str(sum["scope"]) != "选中 2 首" {
		t.Fatalf("摘要里的作用域文案不对：%v", sum["scope"])
	}
	// 快照会把摘要深拷贝成通用类型，id 列表按 []interface{} 断言。
	if ids, _ := sum["scope_ids"].([]interface{}); len(ids) != 2 {
		t.Fatalf("摘要应带上本轮试过的曲目 id：%v", sum["scope_ids"])
	}

	if view.MessageCode != "auto_all_done" {
		t.Fatalf("完成阶段的 message code 不对：%v", view.MessageCode)
	}
	params := view.MessageParams
	if params == nil {
		t.Fatalf("完成阶段应带参数：%v", view)
	}
	if core.Str(params["scope_code"]) != "tracks" || core.NumOr(params["scope_n"], 0) != 2 {
		t.Fatalf("作用域参数不对：%v", params)
	}
	if core.NumOr(params["lyrics"], -1) != 1 || core.NumOr(params["save_failed"], -1) != 1 {
		t.Fatalf("完成参数应反映本轮计数：%v", params)
	}
}
