package scan

// 扫描结果的收尾：清理残留字段、离线判重、统计与封面提交。
import (
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

// finalizeScanTracks 在写库前对整个结果集做一次统一收口。
func finalizeScanTracks(tracks []Obj) {
	stripEmbeddedCoverFields(tracks)
	pruneDuplicateLrcIssues(tracks)
	annotateDuplicateLyrics(tracks)
	// 上面的离线判重（以及 assignAlbumArtists 等）是在 ApplyManual 之后才 AddIssue 的，
	// 会把人工标记（已处理/纯音乐/非双语）抑制掉的提示又加回来——表现就是标记还在、
	// 重新扫描后提示却复现。这里对每首带标记的曲目再统一压一次，幂等。
	for _, t := range tracks {
		ApplyManual(t, ManualOf(t), nil)
		RecomputeStatus(t)
	}
}

// stripEmbeddedCoverFields 清掉 track 里残留的 cover_embedded。旧版把 []byte
// 直接存进 tracks.json，json roundtrip 后变 base64 string，膨胀 JSON 导致
// Marshal 峰值内存 8GB+。新版统一用 cover_embedded_path 存文件路径。
func stripEmbeddedCoverFields(tracks []Obj) {
	for _, t := range tracks {
		delete(t, "cover_embedded")
	}
}

// pruneDuplicateLrcIssues 去掉上一轮遗留的「歌词共用」提示，本次重新判定。
func pruneDuplicateLrcIssues(tracks []Obj) {
	for _, t := range tracks {
		var keep []Obj
		for _, i := range IssueList(t) {
			reason := ""
			if e, ok := i["extra"].(Obj); ok {
				reason = core.Str(e["reason"])
			}
			if core.Str(i["code"]) == "lrc_wrong" && reason == "duplicate" {
				continue
			}
			keep = append(keep, i)
		}
		SetIssues(t, keep)
	}
}

// annotateDuplicateLyrics 给共用同一份歌词正文的曲目挂提示。
func annotateDuplicateLyrics(tracks []Obj) {
	byID := map[string]Obj{}
	for _, t := range tracks {
		byID[core.Str(t["id"])] = t
	}
	for _, hit := range DuplicateLyrics(tracks) {
		t := byID[hit.ID]
		if t == nil {
			continue
		}
		var names []string
		for i, n := range hit.Others {
			if i >= 3 {
				break
			}
			names = append(names, "「"+core.OrDefault(n, "未知")+"」")
		}
		AddIssue(t, "lrc_wrong", "medium",
			"与 "+strings.Join(names, "、")+" 共用同一份歌词正文，可能不是本曲的歌词",
			"replace_lyric", Obj{"reason": "duplicate"})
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

// scanStats 汇总本次扫描的计数。这些数字直接进前端「扫描完成」摘要。
func scanStats(tracks []Obj, dis scanDiscovery, orphans []string, full bool) Obj {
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
	return Obj{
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
