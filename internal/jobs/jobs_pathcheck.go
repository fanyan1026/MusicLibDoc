package jobs

// 路径体检任务：逐首读标签，比较「标签算出来的路径」和「磁盘上的实际路径」。
// 只读，不改任何文件；结果落 data/pathdrift.json，前端读缓存。

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/organize"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// 体检结果文件名，和曲库、账本同目录。
const pathDriftFile = "pathdrift.json"

// PathDriftFile 返回体检缓存的绝对路径。
func PathDriftFile() string { return filepath.Join(store.DataDir(), pathDriftFile) }

// 体检缓存的读—改—写要互斥，落盘用「临时文件 + rename」原子替换：
// 重排（RemovePathDrift）和体检收尾（整份覆盖）会并发写同一份 pathdrift.json，
// 直接 os.WriteFile 既可能被读到半截 JSON，也会让刚修好的条目被旧结果写回。
var driftMu sync.Mutex

func writePathDriftLocked(res *organize.CheckResult) error {
	b, err := json.Marshal(res)
	if err != nil {
		return err
	}
	// 与 intake.json 同样用 store 的原子写（临时文件 + fsync + rename）：
	// 固定 .tmp + 无 fsync 在断电/双进程下会丢最新结果或留下半截临时文件。
	return store.AtomicWrite(PathDriftFile(), string(b))
}

// ResetPathDrift 清空体检缓存。
//
// 给「重建」用：库结构整体变过之后，旧结果里的路径全都不存在了。
// 这里直接写一份空结果，前端看到的就是「还没体检过」，不会拿旧路径误导人。
func ResetPathDrift() {
	driftMu.Lock()
	defer driftMu.Unlock()
	_ = writePathDriftLocked(&organize.CheckResult{Drift: []organize.Drift{}})
}

// StartPathCheck 启动一次路径体检。返回 nil 表示已有重任务在跑。
//
// 占扫描槽位：体检要逐首读盘、读标签，和扫描叠着跑只会让两边都变慢，
// 而且体检期间不应有自动任务在改文件。
func StartPathCheck() *Job {
	if !ScanJobBusy.CompareAndSwap(false, true) {
		return nil
	}
	j := NewJob("路径体检", "pathcheck")
	j.HoldsScanSlot.Store(true)
	return Default.Submit(j, func(j *Job) {
		var released atomic.Bool
		release := func() {
			if released.CompareAndSwap(false, true) {
				j.ReleaseQueuedSlots()
			}
		}
		defer release()

		cfg, doneCfg := jobConfig(j)
		defer doneCfg()

		var tracks store.Obj
		store.DbRead(func(db core.Obj) { tracks = store.DbTracks(db) })
		// 进度只按「有路径、实际参与检查」的曲目算：空路径/无记录的在
		// CheckPaths 里直接跳过，按总数算会让进度条长时间停在 100% 以下。
		total := 0
		for _, raw := range tracks {
			if t, ok := raw.(core.Obj); ok && strings.TrimSpace(core.Str(t["path"])) != "" {
				total++
			}
		}
		j.SetTotal(total)
		j.SetStage("体检", fmt.Sprintf("逐首读取标签，共 %d 首…", total))

		res, err := organize.CheckPaths(cfg, func(step, total int, name string) bool {
			j.Tick(step, name)
			return !j.Cancelled()
		})
		if err != nil {
			j.SetStage("失败", err.Error())
			j.SetSummary(core.Obj{"error": err.Error()})
			j.Logf("error", err.Error())
			j.SetStatus("error")
			return
		}
		// 取消时 CheckPaths 返回的是半截结果：不能拿它覆盖上一次完整缓存，
		// 否则用户点一次取消，页面上的体检结论就被残缺数据替换了。
		if j.Cancelled() {
			j.Logf("warn", "体检已取消，保留上一次的完整结果")
			j.SetStage("已取消", "体检已取消，上次结果未改动")
			j.SetStatus("cancelled")
			return
		}

		// 体检是逐首读盘算出来的快照：跑的过程中用户可能已经把某首重排好了。
		// 收尾写盘前按曲库当前 path 过滤一遍，否则整份覆盖会把刚修好的条目
		// 重新写回去，页面刷新又看到「位置不符」。
		res.Drift = dropCorrectedDrift(res.Drift)
		driftMu.Lock()
		wErr := writePathDriftLocked(res)
		driftMu.Unlock()
		if wErr != nil {
			j.Logf("warn", "体检结果保存失败："+wErr.Error())
		}

		for _, d := range res.Drift {
			if len(d.Path) > 0 {
				j.Logf("warn", fmt.Sprintf("%s：%s → %s", d.Reason, filepath.Base(d.Path), filepath.Base(d.Expected)))
			}
		}
		j.SetSummary(core.Obj{
			"checked": res.Checked, "drift": len(res.Drift),
			"missing": res.Missing, "failed": res.Failed, "no_rule": res.NoRule,
		})
		j.SetStage("完成", fmt.Sprintf("体检 %d 首：%d 首路径错位，%d 首文件已不在原位，%d 首读不出标签，%d 首标签不足",
			res.Checked, len(res.Drift), res.Missing, res.Failed, res.NoRule))
		j.SetStatus("done")
	})
}

// dropCorrectedDrift 写盘前对一遍曲库：体检快照之后被重排（路径或 ID 变了）
// 或已被删除的条目不再写回缓存。
func dropCorrectedDrift(items []organize.Drift) []organize.Drift {
	if len(items) == 0 {
		return items
	}
	var tracks store.Obj
	store.DbRead(func(db core.Obj) { tracks = store.DbTracks(db) })
	out := make([]organize.Drift, 0, len(items))
	for _, d := range items {
		t, ok := tracks[d.ID].(core.Obj)
		if !ok {
			// 记录已不在曲库（被重排换了 ID 或被删除）：这条结论已过期。
			continue
		}
		if cur := strings.TrimSpace(core.Str(t["path"])); cur != "" &&
			filepath.Clean(cur) != filepath.Clean(d.Path) {
			continue
		}
		out = append(out, d)
	}
	return out
}

// RemovePathDrift 把重排成功的一条从缓存里摘掉，前端刷新后不会再看到它。
func RemovePathDrift(id string) {
	if id == "" {
		return
	}
	driftMu.Lock()
	defer driftMu.Unlock()
	cur := loadPathDriftLocked()
	if cur.At == 0 {
		return
	}
	kept := cur.Drift[:0]
	removed := false
	for _, d := range cur.Drift {
		if d.ID == id {
			removed = true
			continue
		}
		kept = append(kept, d)
	}
	if !removed {
		return
	}
	cur.Drift = kept
	_ = writePathDriftLocked(cur)
}

// LoadPathDrift 读体检缓存。文件不存在返回空结果（前端据此提示「还没体检过」）。
func LoadPathDrift() *organize.CheckResult {
	driftMu.Lock()
	defer driftMu.Unlock()
	return loadPathDriftLocked()
}

func loadPathDriftLocked() *organize.CheckResult {
	empty := &organize.CheckResult{Drift: []organize.Drift{}}
	b, err := os.ReadFile(PathDriftFile())
	if err != nil {
		return empty
	}
	var res organize.CheckResult
	if err := json.Unmarshal(b, &res); err != nil {
		return empty
	}
	if res.Drift == nil {
		res.Drift = []organize.Drift{}
	}
	return &res
}
