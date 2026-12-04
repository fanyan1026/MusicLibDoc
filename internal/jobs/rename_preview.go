package jobs

// 重命名前预览：只读接口，把「现路径 → 新路径」算出来给前端勾选，
// 本身不写文件、不建备份、不改曲目；用户确认后再照旧走 /api/fix。

import (
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/fix"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
)

// RenamePreviewMax 一次预览最多返回多少条，避免整库几万首时把响应撑爆。
const RenamePreviewMax = 500

// defaultRenamePreviewActions 是默认纳入预览的修复动作。
var defaultRenamePreviewActions = []string{"rename_lrc", "adopt_named_lrc", "rename_audio"}

// PreviewRename 按曲目/专辑/歌手范围生成重命名预览。返回 (payload, errMsg)，
// errMsg 非空时表示范围或参数被拒绝，应作为 400 返回。
func PreviewRename(req core.Obj) (core.Obj, string) {
	actions := parseStringList(req["actions"])
	if len(actions) == 0 {
		actions = defaultRenamePreviewActions
	} else {
		for _, a := range actions {
			if !contains(defaultRenamePreviewActions, a) {
				return nil, "不支持的预览动作：" + a
			}
		}
	}
	explicit := parseStringList(req["ids"])
	albumIDs := parseStringList(req["album_ids"])
	artistIDs := parseStringList(req["artist_ids"])

	// 预览是只读全量遍历：先把 id 列表转成集合，避免每首曲目都做一遍
	// O(ids) 的线性查找（整库数万首 × 数百 ids 会明显拖慢预览）。
	idSet := func(list []string) map[string]bool {
		if len(list) == 0 {
			return nil
		}
		m := make(map[string]bool, len(list))
		for _, s := range list {
			m[s] = true
		}
		return m
	}
	explicitSet := idSet(explicit)
	albumSet := idSet(albumIDs)
	artistSet := idSet(artistIDs)

	tracks := TrackList()
	items := []core.Obj{}
	counts := core.Obj{"total": 0, "rename_audio": 0, "rename_lrc": 0, "adopt": 0, "conflict": 0, "error": 0, "skip": 0}
	seenTrack := map[string]bool{}
	scope := fix.NewRenameScope()
	truncated := false

	for _, t := range tracks {
		if explicitSet != nil && !explicitSet[core.Str(t["id"])] {
			continue
		}
		if albumSet != nil && !albumSet[core.Str(t["album_id"])] {
			continue
		}
		if artistSet != nil && !artistSet[core.Str(t["artist_id"])] {
			continue
		}
		issues := scan.IssueList(t)
		for _, is := range issues {
			act := core.Str(is["fix"])
			if !contains(actions, act) {
				continue
			}
			// 同一首曲目只预览一次改名，避免多条歌词问题重复列出。
			key := core.Str(t["id"]) + "|" + act
			if seenTrack[key] {
				continue
			}
			seenTrack[key] = true
			item, err := fix.PlanRename(t, is, scope)
			if err != nil {
				item = core.Obj{
					"id": core.Str(t["id"]), "name": core.Str(t["name"]),
					"action": act, "status": fix.RenameError, "reason": err.Error(),
					"kind":     renameKindOf(act),
					"old_path": core.Str(t["path"]), "new_path": "",
				}
				counts["error"] = counts["error"].(int) + 1
			}
			item = fix.FinalizeRenameItem(item, scope)
			switch core.Str(item["status"]) {
			case fix.RenameConflict:
				counts["conflict"] = counts["conflict"].(int) + 1
			case fix.RenameSkip:
				counts["skip"] = counts["skip"].(int) + 1
			}
			if err == nil {
				switch core.Str(item["kind"]) {
				case fix.RenameKindAudio:
					counts["rename_audio"] = counts["rename_audio"].(int) + 1
				case fix.RenameKindLrc:
					counts["rename_lrc"] = counts["rename_lrc"].(int) + 1
				case fix.RenameKindAdopt:
					counts["adopt"] = counts["adopt"].(int) + 1
				}
			}
			counts["total"] = counts["total"].(int) + 1
			items = append(items, item)
			if len(items) >= RenamePreviewMax {
				truncated = true
				break
			}
		}
		if truncated {
			break
		}
	}
	return core.Obj{"ok": true, "items": items, "counts": counts, "truncated": truncated}, ""
}

func renameKindOf(action string) string {
	switch action {
	case "rename_audio":
		return fix.RenameKindAudio
	case "adopt_named_lrc":
		return fix.RenameKindAdopt
	}
	return fix.RenameKindLrc
}
