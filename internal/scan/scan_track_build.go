package scan

// 单首曲目记录的构建：签名、复用快路径、解析与旧状态合并。单独成文件，
// 让 scan_library_run.go 只留扫描调度与结果收拢。

import "github.com/fanyan1026/MusicLibDoc/internal/core"

// oldTrackOf 查一首歌的旧记录与它原来所在的别名路径（没有旧记录时 old 为 nil）。
func (c *scanCtx) oldTrackOf(j scanJob) (id string, old Obj, aliasFrom string) {
	id = TrackID(j.path)
	old, aliasFrom = c.lookupOld(id)
	return id, old, aliasFrom
}

// trackSigOf 按本次扫描模式算曲目签名：复用路径只 stat 不读整首标签，歌词签名在
// 大小与 mtime 未变时沿用旧 MD5。
func (c *scanCtx) trackSigOf(j scanJob, old Obj) (string, []interface{}, []interface{}) {
	lp := c.pair[j.path]
	var lrcSig []interface{}
	if c.full {
		lrcSig = LrcSigArr(lp)
	} else {
		lrcSig = LrcSigArrCached(lp, old)
	}
	return lp, lrcSig, TrackSig(j.path, lrcSig, c.cfg)
}

// reuseOldTrack 判断这条旧记录能否原样沿用（增量模式下路径、规则版本与签名都没变）。
// 能复用时直接返回克隆的旧记录并打上 reused 标记；不复用返回 nil。
func (c *scanCtx) reuseOldTrack(j scanJob, old Obj, sig []interface{}) Obj {
	if c.full || old == nil || core.Str(old["path"]) != j.path || core.Str(old["rules"]) != RulesVer {
		return nil
	}
	oldSig, ok := old["sig"]
	if !ok || !SameSig(oldSig, sig) {
		return nil
	}
	rec := core.CloneObj(old)
	rec["reused"] = true
	return rec
}

// fastReuse 是 worker 里的免解析快路径：能在不读标签/封面的前提下判定复用，
// 就不进令牌桶、不走 inspect。之前的节流按「每首」放令牌，复用曲目也占一份，
// 整库增量扫描被卡成和强制全量一样的节拍；复用实际几乎不耗 CPU/IO，不该吃令牌。
// ok=false 时由调用方按原流程 process（它会重新判定一次签名，仅未复用曲目走这条）。
func (c *scanCtx) fastReuse(j scanJob) (rec Obj, aliasFrom string, ok bool) {
	if c.full {
		return nil, "", false
	}
	_, old, aliasFrom := c.oldTrackOf(j)
	if old == nil {
		return nil, "", false
	}
	_, _, sig := c.trackSigOf(j, old)
	rec = c.reuseOldTrack(j, old, sig)
	if rec == nil {
		return nil, "", false
	}
	return rec, aliasFrom, true
}

// buildTrack 解析并合并旧记录状态，产出本次扫描的曲目记录。
func (c *scanCtx) buildTrack(j scanJob, id string, old Obj, aliasFrom string) (Obj, string) {
	lp, lrcSig, sig := c.trackSigOf(j, old)
	if rec := c.reuseOldTrack(j, old, sig); rec != nil {
		return rec, aliasFrom
	}
	// 按文件大小申请全局内存预算：M4A / WAV / APE 仍可能整文件读入，
	// 仅靠 4 个 worker 挡不住大文件并发峰值。
	weight := c.budget.acquire(estimatedReadBytes(j.path))
	if weight == 0 {
		// 预算已关闭：扫描被取消了，排在后面的曲目不再读盘。
		return nil, ""
	}
	defer c.budget.release(weight)
	rec := inspectTrackWithCovers(j.path, lp, c.cfg, c.covers, transHintOf(old, lrcSig))
	if rec == nil {
		return nil, ""
	}
	if AudioReadFailed(rec) && old != nil {
		// 全库扫描遇到暂时读不了的文件时，inspect 只能给出文件名/目录名兜底值。
		// 有旧记录就沿用它，避免把有效标题/歌手/专辑/标签/时长/封面覆盖成假值；
		// 路径和签名仍用本次扫描结果，下一次能读时再正常更新。
		oldMtime := rec["mtime"]
		rec = core.CloneObj(old)
		rec["path"] = j.path
		if oldMtime != nil {
			rec["mtime"] = oldMtime
		}
		// 旧封面必须仍在磁盘上且是非空普通文件；否则清掉引用，
		// 让前端回退到重新探测/内嵌封面，而不是指向一个 404 路径。
		dropInvalidCoverRef(rec)
	}
	// 读音频失败标记只服务于本次扫描判断，不进扫描结果/曲库。
	ClearAudioReadError(rec)
	rec["sig"] = sig
	rec["rules"] = RulesVer
	rec["reused"] = false
	if old != nil {
		inheritOldTrackState(rec, old)
	}
	ApplyManual(rec, ManualOf(old), ManualOf(rec))
	if aliasFrom != "" {
		// 记录必须改用主路径的 ID，否则写库时仍落在旧别名 ID 上，下次扫描
		// 找不到对应记录，人工字段还是会丢。上面按旧记录合并只覆盖了
		// 核对结论和 manual，其余随曲目保存的状态在这里补齐。
		rec["id"] = id
		inheritAliasState(rec, old)
	}
	return rec, aliasFrom
}

// inheritOldTrackState 搬运旧记录里与解析结果无关的人工/核对状态。
func inheritOldTrackState(rec, old Obj) {
	if ov, ok := old["verify"]; ok {
		rec["verify"] = ov
		ApplyVerdict(rec, RulesVer)
	}
	if oc, ok := old["compare"]; ok {
		rec["compare"] = oc
		ApplyCompare(rec, RulesVer)
	}
	if _, ok := old["edited_at"]; ok {
		rec["edited_at"] = old["edited_at"]
	}
	if ov, ok := old["lyric_review"]; ok {
		rec["lyric_review"] = ov
	}
}
