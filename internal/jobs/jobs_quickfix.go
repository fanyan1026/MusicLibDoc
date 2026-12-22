package jobs

// 快速修复任务：只处理能被本地动作覆盖的曲目，并支持回滚。
import (
	"os"
	"path/filepath"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/fix"
	"github.com/fanyan1026/MusicLibDoc/internal/intake"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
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

func boolReq(req map[string]any, key string, def bool) bool {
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
func localTimelineMissing(t map[string]any) bool {
	p := core.Str(t["lrc_path"])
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

func hasLocalActions(t map[string]any, cfg map[string]any) bool {
	renameOn, _ := cfg["rename_audio_with_lrc"].(bool)
	for _, is := range scan.IssueList(t) {
		fix := core.Str(is["fix"])
		if fix == "" || fix == "download_lyric" {
			continue
		}
		if b, _ := is["manual"].(bool); b {
			continue
		}
		if fix == "rename_audio" && !renameOn {
			continue
		}
		return true
	}
	return false
}

// newBlockedFixJob 是「参数不满足、立即报错」的占位任务。
// 它不走修复执行流程，因此不能持有修复/扫描槽位——否则收尾时会把别人正在用的
// FixJobBusy / ScanJobBusy 置回空闲。

func newBlockedFixJobFor(m *Manager) *Job {
	j := m.NewJob("批量修复", "fix")
	j.HoldsFixSlot.Store(false)
	j.HoldsScanSlot.Store(false)
	return j
}

func (m *Manager) blockedFixSubmit(msg, code string) *Job {
	j := newBlockedFixJobFor(m)
	return m.Submit(j, func(j *Job) {
		j.SetStatus("error")
		j.LogC("error", msg, code)
	})
}

func (m *Manager) StartQuickFix(req QuickFixRequest) *Job {
	codes := req.Codes
	if req.Code != "" && len(codes) == 0 {
		codes = []string{req.Code}
	}
	var ids []string
	albumIDs := req.AlbumIDs
	artistIDs := req.ArtistIDs
	explicit := req.IDs // 曲目列表中勾选后一键修复：只动这些曲目
	if len(explicit) == 0 && len(albumIDs) == 0 && len(artistIDs) == 0 {
		return m.blockedFixSubmit("没有指定曲目、专辑或歌手范围，已拒绝全库修复", "fix_no_scope")
	}
	for _, t := range m.repo().ListTracks() {
		if len(explicit) > 0 && !core.Contains(explicit, t.ID) {
			continue
		}
		if len(albumIDs) > 0 && !core.Contains(albumIDs, t.AlbumID) {
			continue
		}
		if len(artistIDs) > 0 && !core.Contains(artistIDs, t.ArtistID) {
			continue
		}
		for _, is := range t.Issues {
			if core.Contains(codes, is.Code) || len(codes) == 0 {
				ids = append(ids, t.ID)
				break
			}
		}
	}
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

// rollbackRenamed 在改名动作之后、曲库保存失败时把磁盘搬回原位。
// base 是动作前的记录，fresh 是动作后的记录；只有路径确实变了才动文件。
// 返回 true 表示要么没改名、要么已成功回滚。
func rollbackRenamed(base, fresh model.Track) bool {
	bp, fp := base.Path, fresh.Path
	ok := true
	if bp != "" && fp != "" && filepath.Clean(bp) != filepath.Clean(fp) {
		if _, err := os.Stat(fp); err == nil {
			if _, err := os.Stat(bp); err != nil {
				if err := os.Rename(fp, bp); err != nil {
					Logf("ERROR", "Rename rollback failed: "+fp+" → "+bp+"："+err.Error())
					ok = false
				}
			} else {
				// 原位又出现了同名文件（别处刚放进来），不能覆盖，只能报错。
				Logf("ERROR", "Rename rollback abandoned: a same-name file already exists at the original path "+bp)
				ok = false
			}
		} else {
			ok = false
		}
		if ok {
			if led, err := intake.Default(); err == nil {
				if _, serr := led.RelocateChecked(fp, bp); serr != nil {
					Logf("WARN", "Failed to update the intake ledger after rename rollback: "+serr.Error())
				}
			}
		}
	}
	bl, fl := base.LrcPath, fresh.LrcPath
	if ok && bl != "" && fl != "" && filepath.Clean(bl) != filepath.Clean(fl) {
		if _, err := os.Stat(fl); err == nil {
			if _, err := os.Stat(bl); err != nil {
				if err := os.Rename(fl, bl); err != nil {
					Logf("WARN", "Lyrics rename rollback failed: "+fl+" → "+bl+": "+err.Error())
				}
			}
		}
	}
	return ok
}
