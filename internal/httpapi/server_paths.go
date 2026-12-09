package httpapi

// 路径体检与重排。体检只读；重排是人工确认之后的单条搬移，绝不批量自动搬。

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/intake"
	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
	"github.com/fanyan1026/MusicLibDoc/internal/media"
	"github.com/fanyan1026/MusicLibDoc/internal/organize"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// handlePathCheckRun 启动一次路径体检（任务化）。
func handlePathCheckRun(w http.ResponseWriter, r *http.Request) {
	if !RequireWrite(w, r) {
		return
	}
	job := jobs.StartPathCheck()
	if job == nil {
		WriteErr(w, 409, "已有扫描、整理或全自动任务在进行，请等它结束后再体检")
		return
	}
	WriteJSON(w, 200, core.Obj{"ok": true, "job": job.Snapshot()})
}

// handlePathDrift 返回上次体检的缓存结果。
func handlePathDrift(w http.ResponseWriter, r *http.Request) {
	res := jobs.LoadPathDrift()
	items := res.Drift
	if items == nil {
		items = []organize.Drift{}
	}
	// 只读访客不下发部署绝对路径：保留曲名/艺人/原因，位置只给文件名。
	var out interface{} = items
	if GatewayViewer(r) {
		masked := make([]core.Obj, 0, len(items))
		for _, it := range items {
			o := core.Obj{
				"id": it.ID, "path": viewerPath(r, it.Path), "expected": viewerPath(r, it.Expected),
				"reason": it.Reason, "title": it.Title, "artist": it.Artist,
				"album": it.Album, "size": it.Size,
			}
			masked = append(masked, o)
		}
		out = masked
	}
	WriteJSON(w, 200, core.Obj{
		"at": res.At, "checked": res.Checked, "missing": res.Missing,
		"failed": res.Failed, "no_rule": res.NoRule, "items": out,
	})
}

// relocateTrackFile 把文件从 from 搬到 dst，并同步曲库里的 path/name。
//
// 曲库写失败时必须把文件搬回原位：磁盘已经搬走、曲库还指着旧路径是最坏的
// 不一致——用户看到「已搬移」，重启后曲库里的路径却指向一个空位置。store.DbWrite
// 在损坏保护/落盘失败时会返回错误（见其约定），这里不能丢弃。
func relocateTrackFile(id, from, dst string) (string, error) {
	if err := organize.MoveFile(from, dst); err != nil {
		return "", fmt.Errorf("搬移失败：%w", err)
	}
	// 曲目 ID 是路径的哈希：搬完不改 ID，下一次增量扫描会按新路径生成新记录、
	// 把旧记录当删除，人工标记/核对结论/歌词路径全部丢。这里连键一起换掉。
	newID := scan.TrackID(dst)
	updated := false
	err := store.DbWrite(func(db core.Obj) {
		tracks := store.DbTracks(db)
		old, ok := tracks[id].(core.Obj)
		if !ok {
			return
		}
		nt := core.CopyObj(old)
		nt["path"] = dst
		nt["name"] = filepath.Base(dst)
		nt["album_dir"] = filepath.Dir(dst)
		nt["id"] = newID
		delete(tracks, id)
		tracks[newID] = nt
		updated = true
	})
	if err == nil && updated {
		return newID, nil
	}
	if err == nil {
		// 写库成功但记录不在（并发扫描刚好把这首删掉）：同样不能算搬移成功，
		// 否则曲库里没有任何记录指向新位置，文件等于“隐身”。
		err = fmt.Errorf("曲库里已找不到这首曲目（可能被并发扫描移除）")
	}
	if rbErr := organize.MoveFile(dst, from); rbErr != nil {
		return "", fmt.Errorf("曲库更新失败（%v），且回滚搬移也失败（%v）；文件现位于 %s，请手动移回 %s",
			err, rbErr, dst, from)
	}
	return "", fmt.Errorf("曲库更新失败，已把文件移回原位：%w", err)
}

// handlePathRelayout 把一首曲目搬到「当前标签算出来的位置」。
// 只接受单条：批量搬目录的风险太大，人必须逐条看过。
func handlePathRelayout(w http.ResponseWriter, r *http.Request) {
	if !RequireWrite(w, r) {
		return
	}
	// 重排会改文件路径和曲目 ID，必须与扫描/整理/全自动互斥：扫描收尾用
	// 启动时的快照整库替换，刚搬走并换了 ID 的记录会被旧记录顶回，留下
	// 「磁盘已在新位置、曲库指回旧路径」的隐身曲目。
	// 直接占用扫描槽位（与 StartScan 的 CAS 同一把锁），结束后释放。
	if !jobs.ScanJobBusy.CompareAndSwap(false, true) {
		WriteErr(w, 409, "扫描、整理或全自动任务正在进行，请等它结束后再重排")
		return
	}
	defer jobs.ScanJobBusy.Store(false)
	body, ok := ReadBodyOrReject(w, r)
	if !ok {
		return
	}
	id := strings.TrimSpace(core.Str(body["id"]))
	if id == "" {
		WriteErr(w, 400, "缺少曲目 id")
		return
	}
	cfg := store.LoadConfig()
	rule, err := organize.RuleForCatalog(cfg)
	if err != nil {
		WriteErr(w, organizeErrCode(err), organizeErrText(err))
		return
	}

	var track core.Obj
	store.DbRead(func(db core.Obj) {
		if t, ok := store.DbTracks(db)[id].(core.Obj); ok {
			track = t
		}
	})
	if track == nil {
		WriteErr(w, 404, "曲库里没有这首曲目")
		return
	}
	path := strings.TrimSpace(core.Str(track["path"]))
	if path == "" {
		WriteErr(w, 400, "这首曲目没有记录路径")
		return
	}
	// 曲库里的 path 不能盲信：记录被写坏、音乐目录改过之后，重排会去搬库外文件。
	if !store.SafeInside(path, store.MusicDirs(cfg)) {
		WriteErr(w, 403, "曲目路径不在音乐目录内，拒绝搬动")
		return
	}
	info, err := media.ReadAudio(path)
	if err != nil {
		WriteErr(w, 400, "读不出音频标签，先修好文件再重排："+err.Error())
		return
	}
	it := organize.PlanFile(info, rule, nil)
	if it.Blocked || it.Conflict == "unknown" {
		WriteErr(w, 400, "标签不足以算路径（缺专辑/艺人/标题），先补标签")
		return
	}
	if filepath.Clean(it.Dst) == filepath.Clean(path) {
		WriteJSON(w, 200, core.Obj{"status": "same", "path": path})
		return
	}
	if _, statErr := os.Stat(it.Dst); statErr == nil {
		WriteErr(w, 409, "目标位置已有同名文件，未搬动："+filepath.Base(it.Dst))
		return
	}
	if !store.SafeInside(it.Dst, []string{rule.Root}) {
		WriteErr(w, 400, "目标位置不在音乐库根目录内，拒绝搬动")
		return
	}

	newID, err := relocateTrackFile(id, path, it.Dst)
	if err != nil {
		WriteErr(w, 500, err.Error())
		return
	}

	// 磁盘与曲库此时已一致，再补入库账本：撤销要靠它找到原始位置。
	ledgerErr := ""
	if led, ledErr := intake.Default(); ledErr == nil {
		if _, serr := led.RelocateChecked(path, it.Dst); serr != nil {
			ledgerErr = "文件与曲库已更新，但入库账本保存失败：" + serr.Error()
		}
	} else {
		ledgerErr = "文件与曲库已更新，但入库账本不可用：" + ledErr.Error()
	}
	organize.PruneEmptyDirs(filepath.Dir(path), rule.Root)
	// 曲目 ID 已随路径更换，体检缓存里的旧 ID 也要清掉，否则刷新还会显示这一条。
	jobs.RemovePathDrift(id)
	jobs.RemovePathDrift(newID)

	WriteJSON(w, 200, core.Obj{
		"status": "moved", "from": path, "to": it.Dst, "id": newID, "ledger_warning": ledgerErr,
	})
}
