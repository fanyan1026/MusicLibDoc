package app

// 整理域的命令/规则：配置合并、路径边界、入库命中判断与执行结果格式化。
// HTTP 仍负责预览/批量请求的解析和 ACL，文件规划与执行在 internal/organize。

import (
	"path/filepath"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/intake"
	"github.com/fanyan1026/MusicLibDoc/internal/organize"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func OrganizeCfg(body core.Obj) core.Obj {
	cfg := store.LoadConfig()
	if len(body) == 0 {
		return cfg
	}
	raw, ok := body["organize"].(core.Obj)
	if !ok || len(raw) == 0 {
		return cfg
	}
	patch := store.SanitizeConfigPatch(core.Obj{"organize": raw})
	po, ok := patch["organize"].(core.Obj)
	if !ok || len(po) == 0 {
		return cfg
	}
	base := core.Obj{}
	if cur, ok := cfg["organize"].(core.Obj); ok {
		for k, v := range cur {
			base[k] = v
		}
	}
	cfg["organize"] = store.MergeObj(base, po)
	return cfg
}

func IntakeTagTarget(p string) bool {
	clean := filepath.Clean(strings.TrimSpace(p))
	if clean == "" || clean == "." {
		return false
	}
	led, err := intake.Default()
	if err != nil {
		return false
	}
	for _, e := range led.List(0, "", "") {
		if e.Status != intake.StatusPlaced && e.Status != intake.StatusScanned {
			continue
		}
		if strings.EqualFold(filepath.Clean(e.Dst), clean) {
			return true
		}
	}
	return false
}

// OrganizePreviewItems 把整理规划投影成预览条目；allowed 负责逐曲目 ACL。
// 路径级 ACL 留在 HTTP 层，但字段映射、空随行文件和警告判定属于应用层。
func OrganizePreviewItems(items []organize.Item, allowed func(string) bool) []core.Obj {
	out := make([]core.Obj, 0, len(items))
	for _, it := range items {
		if it.Src != "" && allowed != nil && !allowed(it.Src) {
			continue
		}
		lyric, cover := "", ""
		if it.Lyric != "" {
			lyric = filepath.Base(it.Lyric)
		}
		if it.Cover != "" {
			cover = filepath.Base(it.Cover)
		}
		out = append(out, core.Obj{
			"src": it.Src, "dst": it.Dst, "dir": it.DstDir, "name": it.DstName,
			"ext": it.Ext, "conflict": it.Conflict, "verdict": it.Verdict,
			"reason": it.Reason, "quality": it.Quality, "target_quality": it.TargetQuality,
			"title": it.Title, "artist": it.Artist, "album_artist": it.AlbumArtist, "album": it.Album,
			"track": it.Track, "disc": it.Disc, "year": it.Year,
			"category": it.Category, "size": it.Size, "duration": it.Duration,
			"notes": it.Notes, "dir_hint": it.DirHint, "reused": it.ReusedDir,
			"blocked": it.Blocked,
			"lyric":   lyric, "cover": cover,
			"warn": it.Conflict == "" && (len(it.Notes) > 0 || it.DirHint != ""),
		})
	}
	return out
}

// OrganizePreviewSummary 生成预览汇总；inbox_total/limit 记录截断前的总量。
func OrganizePreviewSummary(res *organize.CollectResult) core.Obj {
	summary := organize.Summarize(res.Items)
	return core.Obj{
		"total": summary.Total, "ready": summary.Ready, "warned": summary.Warned,
		"conflicts": summary.Conflicts, "uncertain": summary.Uncertain,
		"inbox_total": res.Total, "limit": res.Limit, "truncated": res.Truncated(),
	}
}

// OrganizeStyle 读取当前整理配置，按库内曲目路径反推命名风格。
func OrganizeStyle() core.Obj {
	cfg := store.LoadConfig()
	org, _ := cfg["organize"].(core.Obj)
	root := strings.TrimSpace(core.Str(org["root"]))
	var tracks store.Obj
	store.DbRead(func(db core.Obj) { tracks = store.DbTracks(db) })
	paths := make([]string, 0, len(tracks))
	for _, raw := range tracks {
		t, ok := raw.(core.Obj)
		if !ok {
			continue
		}
		if p := strings.TrimSpace(core.Str(t["path"])); p != "" {
			paths = append(paths, p)
		}
	}
	out := core.Obj{"presets": organize.Presets(), "root": root, "tracks": len(paths)}
	if g, ok := organize.DetectTemplate(paths, root); ok {
		out["detected"] = g
	}
	return out
}
