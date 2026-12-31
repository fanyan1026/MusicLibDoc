package scan

// 单首曲目记录的构建：签名、复用快路径、解析与旧状态合并。单独成文件，
// 让 scan_library_run.go 只留扫描调度与结果收拢。

import (
	"fmt"
	"sync/atomic"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/tracksig"
)

// trackAnalyzer 是单曲分析阶段。它只持有解析一首歌需要的只读输入和一个
// 标脏回调，不持有断点、进度或池状态。
type trackAnalyzer struct {
	cfg       Config
	full      bool
	prev      map[string]model.Track
	legacy    map[string]legacyTrack
	pair      map[string]string
	covers    *embeddedCoverSession
	budget    *memBudget
	markDirty func(string)
	// statMemo 是本次扫描独占的 stat 缓存，随扫描上下文创建与丢弃。
	statMemo *statMemo
	// logf 是本次扫描注入的日志钩子；为 nil 时回退包级 Logf。
	logf func(level, msg string)
	// panicked 记录 process 内是否发生过被 recover 的解析 panic；调度层据此
	// 把扫描标记为不完整，避免静默漏曲后仍按完整结果提交。
	panicked atomic.Bool
}

func newTrackAnalyzer(cfg Config, full bool, prev map[string]model.Track, legacy map[string]legacyTrack,
	pair map[string]string, covers *embeddedCoverSession, budget *memBudget, markDirty func(string), memo *statMemo) *trackAnalyzer {
	return &trackAnalyzer{
		cfg: cfg, full: full, prev: prev, legacy: legacy, pair: pair,
		covers: covers, budget: budget, markDirty: markDirty, statMemo: memo,
	}
}

// oldTrackOf 查一首歌的旧记录与它原来所在的别名路径（没有旧记录时 hasOld=false）。
func (a *trackAnalyzer) oldTrackOf(j scanJob) (id string, old model.Track, hasOld bool, aliasFrom string) {
	id = TrackID(j.path)
	old, hasOld, aliasFrom = a.lookupOld(id)
	return id, old, hasOld, aliasFrom
}

// trackSigOf 按本次扫描模式算曲目签名：复用路径只 stat 不读整首标签，歌词签名在
// 大小与 mtime 未变时沿用旧 MD5。
func (a *trackAnalyzer) trackSigOf(j scanJob, old model.Track, hasOld bool) (string, []interface{}, []interface{}) {
	lp := a.pair[j.path]
	var lrcSig []interface{}
	if a.full || !hasOld {
		lrcSig = lrcSigArrWith(lp, a.statMemo)
	} else {
		lrcSig = lrcSigArrCachedWith(lp, old, true, a.statMemo)
	}
	return lp, lrcSig, trackSigWith(j.path, lrcSig, a.cfg, a.statMemo)
}

// reuseOldTrack 判断这条旧记录能否原样沿用（增量模式下路径、规则版本与签名都没变）。
// 能复用时直接返回克隆的旧记录并打上 reused 标记；不复用返回 false。
func (a *trackAnalyzer) reuseOldTrack(j scanJob, old model.Track, hasOld bool, sig []interface{}) (model.Track, bool) {
	if a.full || !hasOld || old.Path != j.path || old.Rules != RulesVer {
		return model.Track{}, false
	}
	oldSig := old.Sig
	if !old.HasSig() {
		return model.Track{}, false
	}
	legacy := false
	if !tracksig.SameSig(oldSig, sig) {
		if !tracksig.LegacySigMatches(oldSig, sig) {
			return model.Track{}, false
		}
		legacy = true
	}
	rec := old.Clone()
	// 复用记录也要带上本次签名：旧库是秒级签名时，本次会把它升级成纳秒格式。
	// 自动刮削基线 auto_sig/auto_try_sig 的迁移归 jobs 合并阶段处理，扫描分析器
	// 不再直接写 Auto* 字段。
	rec.Sig = sig
	if legacy {
		id := old.ID
		if id == "" {
			id = TrackID(j.path)
		}
		if a.markDirty != nil {
			a.markDirty(id)
		}
	}
	rec.Reused = true
	return rec, true
}

// fastReuse 是 worker 里的免解析快路径：能在不读标签/封面的前提下判定复用，
// 就不进令牌桶、不走 inspect。之前的节流按「每首」放令牌，复用曲目也占一份，
// 整库增量扫描被卡成和强制全量一样的节拍；复用实际几乎不耗 CPU/IO，不该吃令牌。
// ok=false 时由调用方按原流程 process（它会重新判定一次签名，仅未复用曲目走这条）。
func (a *trackAnalyzer) fastReuse(j scanJob) (rec model.Track, aliasFrom string, ok bool) {
	if a.full {
		return model.Track{}, "", false
	}
	_, old, hasOld, aliasFrom := a.oldTrackOf(j)
	if !hasOld {
		return model.Track{}, "", false
	}
	_, _, sig := a.trackSigOf(j, old, true)
	reused, ok := a.reuseOldTrack(j, old, true, sig)
	if !ok {
		return model.Track{}, "", false
	}
	return reused, aliasFrom, true
}

// buildTrack 解析并合并旧记录状态，产出本次扫描的曲目记录。
func (a *trackAnalyzer) buildTrack(j scanJob, id string, old model.Track, hasOld bool, aliasFrom string) (model.Track, string, bool) {
	lp, lrcSig, sig := a.trackSigOf(j, old, hasOld)
	if rec, ok := a.reuseOldTrack(j, old, hasOld, sig); ok {
		return rec, aliasFrom, true
	}
	// 按文件大小申请全局内存预算：M4A / WAV / APE 仍可能整文件读入，
	// 仅靠 4 个 worker 挡不住大文件并发峰值。
	weight := a.budget.acquire(estimatedReadBytes(j.path, a.statMemo))
	if weight == 0 {
		// 预算已关闭：扫描被取消了，排在后面的曲目不再读盘。
		return model.Track{}, "", false
	}
	defer a.budget.release(weight)
	rec := inspectTrackWithCovers(j.path, lp, a.cfg, a.covers, transHintOf(old, hasOld, lrcSig), a.statMemo)
	if AudioReadFailed(rec) && hasOld {
		// 全库扫描遇到暂时读不了的文件时，inspect 只能给出文件名/目录名兜底值。
		// 有旧记录就沿用它，避免把有效标题/歌手/专辑/标签/时长/封面覆盖成假值；
		// 路径和签名仍用本次扫描结果，下一次能读时再正常更新。本次的读取失败
		// 问题必须带到旧记录上，否则用户在体检里看不到文件已经读不了。
		readIssues := readFailureIssues(rec)
		newMtime := rec.Mtime
		oldLrcPath := old.LrcPath
		rec = old.Clone()
		rec.Path = j.path
		// 歌词配对来自本次目录遍历，与音频标签是否可读无关；必须用本次的
		// 配对结果覆盖旧记录，否则新发现/换路径的 .lrc 永远不会关联。
		rec.LrcPath = lp
		rec.LrcName = core.LrcNameOf(lp)
		if lp != oldLrcPath {
			// 歌词路径变化后旧的正文指纹/统计不再对应当前文件，交给本轮判重重新计算。
			rec.LrcFP = ""
			rec.LrcEncoding = ""
			rec.LrcLines = 0
		}
		if newMtime != 0 {
			rec.Mtime = newMtime
		}
		// 旧封面必须仍在磁盘上且是非空普通文件；否则清掉引用，
		// 让前端回退到重新探测/内嵌封面，而不是指向一个 404 路径。
		dropInvalidCoverRef(&rec)
		// 音频/扩展名读取问题是互斥状态，旧记录里的另一种读失败 issue 不能和
		// 本次结果并存（例如上次 ext_format_mismatch、本次 audio_read_failed）。
		DropIssue(&rec, "audio_read_failed")
		DropIssue(&rec, "ext_format_mismatch")
		for _, is := range readIssues {
			AddIssue(&rec, is.Code, is.Level, is.Detail, is.Fix, GetExtra(is))
		}
	}
	// 读音频失败标记只服务于本次扫描判断，不进扫描结果/曲库。
	ClearAudioReadError(&rec)
	rec.Sig = sig
	rec.Rules = RulesVer
	rec.Reused = false
	if hasOld {
		inheritOldTrackState(&rec, old)
	}
	if aliasFrom != "" {
		// 记录必须改用主路径的 ID，否则写库时仍落在旧别名 ID 上，下次扫描
		// 找不到对应记录，人工字段还是会丢。上面按旧记录合并只覆盖了
		// 核对结论等状态，其余随曲目保存的状态在这里补齐。
		rec.ID = id
		inheritAliasState(&rec, old)
	}
	return applyManualTrack(rec, old, hasOld), aliasFrom, true
}

// readFailureIssues 提取本次读取失败产生的问题，供沿用旧记录时补回。
func readFailureIssues(rec model.Track) []model.Issue {
	var out []model.Issue
	for _, is := range IssueList(rec) {
		switch is.Code {
		case "audio_read_failed", "ext_format_mismatch":
			out = append(out, is)
		}
	}
	return out
}

// inheritOldTrackState 搬运旧记录里与解析结果无关的人工/核对状态。
func inheritOldTrackState(rec *model.Track, old model.Track) {
	if old.Verify != nil {
		rec.SetVerify(old.Verify.Clone())
		applyVerdict(rec, RulesVer)
	}
	if old.Compare != nil {
		rec.SetCompare(old.Compare.Clone())
		applyCompare(rec, RulesVer)
	}
	if old.EditedAt != 0 {
		rec.EditedAt = old.EditedAt
	}
	if old.LyricReview != "" || old.LyricReviewCode != "" || old.LyricReviewParams != nil {
		rec.LyricReview = old.LyricReview
		rec.LyricReviewCode = old.LyricReviewCode
		if old.LyricReviewParams != nil {
			p := *old.LyricReviewParams
			rec.LyricReviewParams = &p
		}
	}
}

// process 解析单首曲目。一个曲目坏掉不能带走整个扫描进程：InspectTrack 之后的
// applyManual / 旧记录合并同样可能 panic，必须整段兜住。
func (a *trackAnalyzer) process(j scanJob) (rec model.Track, aliasFrom string) {
	id := TrackID(j.path)
	old, hasOld, aliasFrom := a.lookupOld(id)
	defer func() {
		if r := recover(); r != nil {
			a.panicked.Store(true)
			scanLogf(a.logf, "ERROR", fmt.Sprintf("Check failed %s: %v", j.path, r))
			if hasOld {
				// 解析器 panic 不等于文件已删除：保留旧记录，只更新路径，
				// 避免全库扫描把一首畸形文件从曲库里静默抹掉。
				oldRec := old.Clone()
				oldRec.Path = j.path
				if aliasFrom != "" {
					oldRec.ID = id
				}
				dropInvalidCoverRef(&oldRec)
				rec = oldRec
				return
			}
			rec = model.Track{}
		}
	}()
	built, aliasFrom, ok := a.buildTrack(j, id, old, hasOld, aliasFrom)
	if !ok {
		return model.Track{}, aliasFrom
	}
	return built, aliasFrom
}

// lookupOld 找这首歌的旧记录。旧库可能把同一个文件记在软链别名路径下，
// 扫描统一到主路径后 ID 变了，必须把别名旧记录当作这首歌的旧记录，否则
// 人工标记、核对结论会随别名记录一起被删掉。复用判定要求路径相同，
// 所以这里不会被误复用。
// 返回的是深拷贝，调用方可以安全修改，不会污染曲库内存里的旧记录。
func (a *trackAnalyzer) lookupOld(id string) (model.Track, bool, string) {
	if t, ok := a.prev[id]; ok {
		return t.Clone(), true, ""
	}
	if lg, ok := a.legacy[id]; ok {
		return lg.rec.Clone(), true, lg.id
	}
	return model.Track{}, false, ""
}

// transHintOf 把旧记录上的「官方译文」来源标记转成 inspect 提示。
// 扫描只重算文件状态，不重新判定歌词来源，所以这个标记必须沿旧记录带进来；
// 丢掉它会让「平台明确没有译文」的弱提示在每次全库扫描后变回强提示。
//
// 但这个标记描述的是「磁盘上这份正文」，不是曲目本身。用户手动编辑 .lrc、
// 或第三方工具/同步盘覆盖歌词之后，旧标记就与正文脱钩了，继续沿用会把原词
// 当译文处理（双语整理会直接改坏原词）。所以只有歌词签名与旧记录一致时才
// 沿用，否则丢弃，让内容判定重新跑一遍。
func transHintOf(old model.Track, hasOld bool, lrcSig []interface{}) InspectHint {
	if !hasOld {
		return InspectHint{}
	}
	if !old.HasLrcTrans() {
		return InspectHint{}
	}
	v := old.LrcTrans
	// 旧记录缺歌词签名（早期库）时无法判断正文有没有变，保守沿用原标记。
	if sig, ok := old.Sig.([]interface{}); ok && len(sig) >= 2 {
		if prev, ok := sig[1].([]interface{}); ok {
			// 只比正文 md5：touch 或只改 mtime 不算换了歌词，重扫得到的是同样的
			// 结论，没必要把平台给出的证据丢掉。
			if oldSum, newSum := lrcContentSum(prev), lrcContentSum(lrcSig); oldSum != "" && oldSum != newSum {
				return InspectHint{}
			}
		}
	}
	return InspectHint{LrcTransKnown: true, LrcTrans: v}
}

// lrcContentSum 取歌词签名里的正文 md5；签名不可用时返回空串。
func lrcContentSum(sig []interface{}) string {
	if len(sig) < 3 {
		return ""
	}
	return core.Str(sig[2])
}
