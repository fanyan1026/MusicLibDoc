package jobs

// 快速修复任务：只处理能被本地动作覆盖的曲目，并支持回滚。
import (
	"os"
	"path/filepath"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/atomicfs"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/fix"
	"github.com/fanyan1026/MusicLibDoc/internal/intake"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

func renamedScopeIDs(ids []string, recs []model.Track) []string {
	out := append([]string(nil), ids...)
	for _, rec := range recs {
		prev, next := core.Str(rec.Extra["prev_id"]), rec.ID
		if prev == "" || next == "" || prev == next {
			continue
		}
		for i, id := range out {
			if id == prev {
				out[i] = next
			}
		}
	}
	return out
}

func boolReq(req RequestParams, key string, def bool) bool {
	if b, ok := req[key].(bool); ok {
		return b
	}
	return def
}

func uniqueAlbumIDs(tracks []model.Track) []string {
	seen := map[string]bool{}
	var out []string
	for _, t := range tracks {
		id := t.AlbumID
		if id != "" && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// localTimelineMissing 判断已有 .lrc 是否真的没有可用时间轴。
func localTimelineMissing(t model.Track) bool {
	p := t.LrcPath
	if p == "" {
		return true
	}
	text, _, err := fix.ReadLrcText(p)
	if err != nil {
		return false
	}
	parsed := core.ParseText(core.NormalizeText(text))
	if !parsed.HasTimeline || len(parsed.Entries) == 0 {
		return true
	}
	for _, e := range parsed.Entries {
		if e.Start > 0.05 {
			return false
		}
	}
	return true
}

func hasLocalActions(t model.Track, renameOn bool) bool {
	for _, is := range t.Issues {
		if is.Fix == "" || is.Fix == "download_lyric" {
			continue
		}
		if manual, _ := is.Extra["manual"].(bool); manual {
			continue
		}
		if is.Fix == "rename_audio" && !renameOn {
			continue
		}
		return true
	}
	return false
}

// newBlockedFixJob 是「参数不满足、立即报错」的占位任务。
// 它不走修复执行流程，因此不能持有修复/扫描槽位——否则收尾时会把别人正在用的
// FixJobBusy / 扫描槽位 置回空闲。

func newBlockedFixJobFor(m *Manager) *Job {
	return m.newJobEx("批量修复", "fix", false, nil)
}

func (m *Manager) blockedFixSubmit(msg, code string) *Job {
	j := newBlockedFixJobFor(m)
	return scheduleTask(m, j, blockedFixTask{msg: msg, code: code})
}

type blockedFixTask struct {
	msg, code string
}

func (t blockedFixTask) Run(j *Job) { t.run(j) }

func (t blockedFixTask) run(ctx TaskContext) {
	ctx.SetStatus("error")
	ctx.LogC("error", t.msg, t.code)
}

// collectQuickFixIDs 用集合筛选遍历曲库，收集命中范围且有目标问题的曲目 id。
// 十万级曲库不能克隆整库再线性 Contains，这里 Each 不复制、集合判定 O(1)。
func (m *Manager) collectQuickFixIDs(req QuickFixRequest, codes []string) []string {
	explicit, albumIDs, artistIDs := req.IDs, req.AlbumIDs, req.ArtistIDs
	explicitSet := stringSetOf(explicit)
	albumSet := stringSetOf(albumIDs)
	artistSet := stringSetOf(artistIDs)
	codeSet := stringSetOf(codes)
	var ids []string
	m.repo().Each(func(t model.Track) {
		if len(explicit) > 0 && !explicitSet[t.ID] {
			return
		}
		if len(albumIDs) > 0 && !albumSet[t.AlbumID] {
			return
		}
		if len(artistIDs) > 0 && !artistSet[t.ArtistID] {
			return
		}
		for _, is := range t.Issues {
			if len(codes) == 0 || codeSet[is.Code] {
				ids = append(ids, t.ID)
				break
			}
		}
	})
	return ids
}

func (m *Manager) StartQuickFix(req QuickFixRequest) *Job {
	codes := req.Codes
	if req.Code != "" && len(codes) == 0 {
		codes = []string{req.Code}
	}
	if len(req.IDs) == 0 && len(req.AlbumIDs) == 0 && len(req.ArtistIDs) == 0 {
		return m.blockedFixSubmit("没有指定曲目、专辑或歌手范围，已拒绝全库修复", "fix_no_scope")
	}
	ids := m.collectQuickFixIDs(req, codes)
	if len(ids) == 0 {
		return m.blockedFixSubmit("所选范围内没有匹配的问题，未执行修复（不会回退到全库）", "fix_no_matches")
	}
	acts := []string{}
	for _, c := range codes {
		if a := fix.CodeActions[c]; a != "" && !core.Contains(acts, a) {
			acts = append(acts, a)
		}
	}
	if len(acts) == 0 && len(codes) > 0 {
		return m.blockedFixSubmit("所选问题没有本地自动修复动作（如缺歌词/无时间轴需走「下载歌词」），未执行修复；不会回退到全库", "fix_no_local_action")
	}
	dryRun := false
	if req.DryRun != nil {
		dryRun = *req.DryRun
	}
	fixReq := FixRequest{
		IDs:       ids,
		HasIDs:    true,
		Actions:   acts, // 菜单里的「双语修复」只做双语整理，不再顺带修其它问题
		DryRun:    &dryRun,
		Zh:        req.Zh,
		ZhConvert: req.ZhConvert,
		Bi:        req.Bi,
		FillMeta:  req.FillMeta,
	}
	return m.StartFix(fixReq, "批量修复")
}

// renamePathChanged 判断两个路径是否构成一次实际改名；空路径不参与判断。
func renamePathChanged(oldPath, newPath string) bool {
	return oldPath != "" && newPath != "" && filepath.Clean(oldPath) != filepath.Clean(newPath)
}

// rollbackMoveBack 把 from 搬回 to。两者同时存在且指向同一个文件（Windows
// 仅改大小写、或同 inode 硬链接）不是冲突；仅大小写改名时按原大小写改回名字。
// 返回 handled=false 表示调用方需按各自的缺失/冲突分支记录日志。
func rollbackMoveBack(from, to string) (ok, conflict bool) {
	ff, ferr := os.Stat(from)
	tf, terr := os.Stat(to)
	if ferr != nil {
		return false, false
	}
	if terr != nil {
		if err := atomicfs.RenameRetry(from, to); err != nil {
			return false, false
		}
		return true, false
	}
	if os.SameFile(ff, tf) {
		if filepath.Clean(from) != filepath.Clean(to) && strings.EqualFold(filepath.Clean(from), filepath.Clean(to)) {
			if err := atomicfs.RenameRetry(from, to); err != nil {
				return false, false
			}
		}
		return true, false
	}
	return false, true
}

// rollbackRenamed 在改名动作之后、曲库保存失败时把磁盘搬回原位。
// base 是动作前的记录，fresh 是动作后的记录；只有路径确实变了才动文件。
// 返回 true 表示要么没改名、要么已成功回滚。logf 由任务执行器传入以带上任务 ID。
func rollbackRenamed(base, fresh model.Track, logf func(level, msg string)) bool {
	if logf == nil {
		logf = Logf
	}
	bp, fp := base.Path, fresh.Path
	ok := true
	if renamePathChanged(bp, fp) {
		if _, err := os.Stat(fp); err == nil {
			if moved, conflict := rollbackMoveBack(fp, bp); moved {
				// 已搬回原位（含 Windows 仅大小写改名的名字还原）。
			} else if conflict {
				// 原位又出现了另一个同名文件（别处刚放进来），不能覆盖，只能报错。
				logf("ERROR", "Rename rollback abandoned: a same-name file already exists at the original path "+bp)
				ok = false
			} else if _, berr := os.Stat(bp); berr == nil {
				// 两个名字指向同一文件但大小写回写失败：不能误报成功。
				logf("ERROR", "Rename rollback failed: cannot restore original name "+bp)
				ok = false
			} else {
				logf("ERROR", "Rename rollback failed: "+fp+" → "+bp)
				ok = false
			}
		} else {
			ok = false
		}
		if ok {
			if led, err := intake.Default(); err == nil {
				if _, serr := led.RelocateChecked(fp, bp); serr != nil {
					logf("WARN", "Failed to update the intake ledger after rename rollback: "+serr.Error())
				}
			}
		}
	}
	bl, fl := base.LrcPath, fresh.LrcPath
	if ok && renamePathChanged(bl, fl) {
		if _, err := os.Stat(fl); err == nil {
			if moved, conflict := rollbackMoveBack(fl, bl); moved {
				if fix.SidecarMoved != nil {
					fix.SidecarMoved(fl, bl)
				}
			} else if conflict {
				// 原位和新位置同时存在不同的同名歌词：无法判断哪份是旧歌词，回滚失败，
				// 不能误报成功让调用方以为磁盘已恢复原状。
				logf("ERROR", "Lyrics rename rollback abandoned: both new and original lyrics exist ("+fl+" / "+bl+")")
				ok = false
			} else if _, berr := os.Stat(bl); berr == nil {
				logf("ERROR", "Lyrics rename rollback failed: cannot restore original name "+bl)
				ok = false
			} else {
				logf("ERROR", "Lyrics rename rollback failed: "+fl+" → "+bl)
				ok = false
			}
		} else if _, err := os.Stat(bl); err != nil {
			logf("ERROR", "Lyrics rename rollback failed: neither new nor old lyrics exists ("+fl+" / "+bl+")")
			ok = false
		}
	}
	return ok
}
