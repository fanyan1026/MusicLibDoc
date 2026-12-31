package scan

// 扫描结果的收尾：清理残留字段、离线判重、统计与封面提交。
import (
	"reflect"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

// writerInput 是结果收口阶段的全部输入。Writer 只组装 ScanResult，不写曲库；
// 真正的批量落盘由任务层拿到结果后执行。
type writerInput struct {
	Tracks       []model.Track
	Dirty        map[string]bool
	discovery    discovery
	UsedLrc      map[string]bool
	AliasCarried map[string]string
	Covers       *embeddedCoverSession
	// ShouldStop 在收口完成后读取；停止信号若在判重期间到达，也必须禁止封面 flush。
	ShouldStop func() bool
}

// scanWriter 把分析结果收口成 ScanResult。full 与 deferCoverFlush 是本次调用
// 的固定模式，不随每首曲目变化。
type scanWriter struct {
	full            bool
	deferCoverFlush bool
}

func newScanWriter(full, deferCoverFlush bool) scanWriter {
	return scanWriter{full: full, deferCoverFlush: deferCoverFlush}
}

// Write 完成最终收口：清理残留字段、判重、统计、孤儿歌词与封面提交策略。
func (w scanWriter) Write(in writerInput) ScanResult {
	changedIDs := finalizeScanTracks(in.Tracks, in.Dirty)
	stopped := in.discovery.stopped
	if in.ShouldStop != nil && in.ShouldStop() {
		stopped = true
	}
	orphans := unpairedLrcs(in.discovery.lrc, in.UsedLrc)
	res := ScanResult{
		Tracks:       in.Tracks,
		ChangedIDs:   changedIDs,
		Orphans:      orphans,
		BadRoots:     in.discovery.badRoots,
		Stopped:      stopped,
		SkippedDirs:  skippedPaths(in.discovery.skipped),
		Incomplete:   stopped || len(in.discovery.badRoots) > 0 || hasUnreadableSkipped(in.discovery.skipped),
		AliasCarried: in.AliasCarried,
		Stats:        scanStats(in.Tracks, in.discovery, orphans, w.full),
		coverSession: in.Covers,
	}
	return finishScanResult(res, in.discovery.badRoots, w.deferCoverFlush)
}

// finalizeScanTracks 在写库前对整个结果集做一次统一收口，并返回相对旧库
// 需要落盘的曲目 ID 集合（未复用曲目 + 收尾阶段被改动的复用曲目），供批量
// 写库直接生成显式变更集。
func finalizeScanTracks(tracks []model.Track, dirtyIn map[string]bool) map[string]bool {
	dirty := make(map[string]bool, len(dirtyIn))
	for id := range dirtyIn {
		dirty[id] = true
	}
	for i := range tracks {
		t := &tracks[i]
		if !t.Reused {
			dirty[t.ID] = true
		}
	}
	stripEmbeddedCoverFields(tracks, dirty)
	pruneDuplicateLrcIssues(tracks, dirty)
	annotateDuplicateLyrics(tracks, dirty)
	// 上面的离线判重（以及 assignAlbumArtists 等）是在 ApplyManual 之后才 AddIssue 的，
	// 会把人工标记（已处理/纯音乐/非双语）抑制掉的提示又加回来——表现就是标记还在、
	// 重新扫描后提示却复现。这里对每首带标记的曲目再统一压一次，幂等。
	for i := range tracks {
		t := &tracks[i]
		id := t.ID
		before := finalizeState(*t)
		applyManualSelf(t)
		RecomputeStatus(t)
		if !dirty[id] && !reflect.DeepEqual(before, finalizeState(*t)) {
			dirty[id] = true
		}
	}
	return dirty
}

func finalizeState(t model.Track) []interface{} {
	return []interface{}{
		t.Status, t.IssueCount, t.Issues, t.Manual, t.ManualState,
		t.Instrumental, t.Perfect, t.LrcPath, t.LrcFP,
	}
}

// stripEmbeddedCoverFields 清掉 track 里残留的 cover_embedded。旧版把 []byte
// 直接存进 tracks.json，json roundtrip 后变 base64 string，膨胀 JSON 导致
// Marshal 峰值内存 8GB+。新版统一用 cover_embedded_path 存文件路径。
func stripEmbeddedCoverFields(tracks []model.Track, dirty map[string]bool) {
	for i := range tracks {
		t := &tracks[i]
		if t.HasCoverEmbedded() {
			dirty[t.ID] = true
			t.ClearCoverEmbedded()
		}
	}
}

// pruneDuplicateLrcIssues 去掉上一轮遗留的「歌词共用」提示，本次重新判定。
func pruneDuplicateLrcIssues(tracks []model.Track, dirty map[string]bool) {
	for i := range tracks {
		t := &tracks[i]
		orig := IssueList(*t)
		var keep []model.Issue
		for _, is := range orig {
			reason := ""
			if e, ok := is.Extra["extra"].(map[string]any); ok {
				reason = core.Str(e["reason"])
			}
			if is.Code == "lrc_wrong" && reason == "duplicate" {
				continue
			}
			keep = append(keep, is)
		}
		if len(keep) == len(orig) {
			continue
		}
		dirty[t.ID] = true
		SetIssues(t, keep)
	}
}

// annotateDuplicateLyrics 给共用同一份歌词正文的曲目挂提示。
func annotateDuplicateLyrics(tracks []model.Track, dirty map[string]bool) {
	byID := map[string]*model.Track{}
	oldFP := make([]string, len(tracks))
	for i := range tracks {
		t := &tracks[i]
		byID[t.ID] = t
		oldFP[i] = t.LrcFP
	}
	hits := duplicateLyrics(tracks)
	// duplicateLyrics 会给缺指纹的老记录补算 LrcFP；这一步发生在 finalizeState
	// 取 before 快照之前，必须显式标脏，否则补出的指纹只留在内存、下轮重新读歌词。
	for i := range tracks {
		if tracks[i].LrcFP != oldFP[i] {
			dirty[tracks[i].ID] = true
		}
	}
	for _, hit := range hits {
		t := byID[hit.ID]
		if t == nil {
			continue
		}
		dirty[hit.ID] = true
		var names []string
		for i, n := range hit.Others {
			if i >= 3 {
				break
			}
			names = append(names, "「"+core.OrDefault(n, "未知")+"」")
		}
		AddIssue(t, "lrc_wrong", "medium",
			"与 "+strings.Join(names, "、")+" 共用同一份歌词正文，可能不是本曲的歌词",
			"replace_lyric", model.NoteParams{"reason": "duplicate"})
	}
}

// unpairedLrcs 收集没被任何曲目认领的歌词文件。
func unpairedLrcs(lrcs []string, usedLrc map[string]bool) []string {
	var orphans []string
	for _, p := range lrcs {
		if !usedLrc[p] {
			orphans = append(orphans, p)
		}
	}
	return orphans
}

func skippedPaths(skipped []skippedDir) []string {
	var paths []string
	for _, sk := range skipped {
		paths = append(paths, sk.path)
	}
	return paths
}

func hasUnreadableSkipped(skipped []skippedDir) bool {
	for _, sk := range skipped {
		if !sk.benign {
			return true
		}
	}
	return false
}

// scanStats 汇总本次扫描的计数。这些数字直接进前端「扫描完成」摘要。
func scanStats(tracks []model.Track, dis discovery, orphans []string, full bool) map[string]any {
	paired, missing, bad, warn, reused, checked, instN := 0, 0, 0, 0, 0, 0, 0
	for _, t := range tracks {
		if t.LrcPath != "" {
			paired++
		}
		if t.LrcPath == "" && !t.Instrumental {
			missing++
		}
		switch t.Status {
		case "bad":
			bad++
		case "warn":
			warn++
		}
		if t.Reused {
			reused++
		} else {
			checked++
		}
		if t.Instrumental {
			instN++
		}
	}
	return map[string]any{
		"audio": len(dis.audio), "lrc": len(dis.lrc), "paired": paired, "missing": missing,
		"bad": bad, "warn": warn, "orphan_lrc": len(orphans), "reused": reused,
		"checked": checked, "instrumental": instN, "removed": 0, "full": full,
		"skipped": len(dis.skipped), "cover_failed": 0,
	}
}

// finishScanResult 决定封面暂存是否落盘。扫描阶段只登记封面暂存与 pin，
// 是否落盘由结果返回处的调用约定决定：普通调用在这里提交，任务层可推迟到
// 确认真正要写曲库之后。
func finishScanResult(res ScanResult, badRoots []string, deferCoverFlush bool) ScanResult {
	if res.Stopped {
		res.ReleaseEmbeddedCovers()
		return res
	}
	if !deferCoverFlush {
		// 坏根结果不会被全量任务提交，也不应留下批量无引用封面。
		if len(badRoots) == 0 {
			res.FlushEmbeddedCovers()
		}
		res.ReleaseEmbeddedCovers()
	}
	return res
}
