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
	Tracks       []map[string]any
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
		Tracks:       model.TracksFromObj(in.Tracks),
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
func finalizeScanTracks(tracks []map[string]any, dirtyIn map[string]bool) map[string]bool {
	dirty := make(map[string]bool, len(dirtyIn))
	for id := range dirtyIn {
		dirty[id] = true
	}
	for _, t := range tracks {
		if b, _ := t["reused"].(bool); !b {
			dirty[core.Str(t["id"])] = true
		}
	}
	stripEmbeddedCoverFields(tracks, dirty)
	pruneDuplicateLrcIssues(tracks, dirty)
	annotateDuplicateLyrics(tracks, dirty)
	// 上面的离线判重（以及 assignAlbumArtists 等）是在 ApplyManual 之后才 AddIssue 的，
	// 会把人工标记（已处理/纯音乐/非双语）抑制掉的提示又加回来——表现就是标记还在、
	// 重新扫描后提示却复现。这里对每首带标记的曲目再统一压一次，幂等。
	for _, t := range tracks {
		id := core.Str(t["id"])
		before := finalizeState(t)
		ApplyManual(t, ManualOf(t), nil)
		recomputeStatusRaw(t)
		if !dirty[id] && !reflect.DeepEqual(before, finalizeState(t)) {
			dirty[id] = true
		}
	}
	return dirty
}

func finalizeState(t map[string]any) []interface{} {
	return []interface{}{
		core.Str(t["status"]), t["issue_count"], t["issues"], t["manual"],
		t["instrumental"], t["perfect"], core.Str(t["lrc_path"]), core.Str(t["lrc_fp"]),
	}
}

// stripEmbeddedCoverFields 清掉 track 里残留的 cover_embedded。旧版把 []byte
// 直接存进 tracks.json，json roundtrip 后变 base64 string，膨胀 JSON 导致
// Marshal 峰值内存 8GB+。新版统一用 cover_embedded_path 存文件路径。
func stripEmbeddedCoverFields(tracks []map[string]any, dirty map[string]bool) {
	for _, t := range tracks {
		if _, has := t["cover_embedded"]; has {
			dirty[core.Str(t["id"])] = true
			delete(t, "cover_embedded")
		}
	}
}

// pruneDuplicateLrcIssues 去掉上一轮遗留的「歌词共用」提示，本次重新判定。
func pruneDuplicateLrcIssues(tracks []map[string]any, dirty map[string]bool) {
	for _, t := range tracks {
		orig := issueListRaw(t)
		var keep []map[string]any
		for _, i := range orig {
			reason := ""
			if e, ok := i["extra"].(map[string]any); ok {
				reason = core.Str(e["reason"])
			}
			if core.Str(i["code"]) == "lrc_wrong" && reason == "duplicate" {
				continue
			}
			keep = append(keep, i)
		}
		if len(keep) == len(orig) {
			continue
		}
		dirty[core.Str(t["id"])] = true
		setIssuesRaw(t, keep)
	}
}

// annotateDuplicateLyrics 给共用同一份歌词正文的曲目挂提示。
func annotateDuplicateLyrics(tracks []map[string]any, dirty map[string]bool) {
	byID := map[string]map[string]any{}
	for _, t := range tracks {
		byID[core.Str(t["id"])] = t
	}
	for _, hit := range duplicateLyrics(tracks) {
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
		addIssueRaw(t, "lrc_wrong", "medium",
			"与 "+strings.Join(names, "、")+" 共用同一份歌词正文，可能不是本曲的歌词",
			"replace_lyric", map[string]any{"reason": "duplicate"})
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
func scanStats(tracks []map[string]any, dis discovery, orphans []string, full bool) map[string]any {
	paired, missing, bad, warn, reused, checked, instN := 0, 0, 0, 0, 0, 0, 0
	for _, t := range tracks {
		if core.Str(t["lrc_path"]) != "" {
			paired++
		}
		if core.Str(t["lrc_path"]) == "" {
			if b, _ := t["instrumental"].(bool); !b {
				missing++
			}
		}
		switch core.Str(t["status"]) {
		case "bad":
			bad++
		case "warn":
			warn++
		}
		if b, _ := t["reused"].(bool); b {
			reused++
		} else {
			checked++
		}
		if b, _ := t["instrumental"].(bool); b {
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
