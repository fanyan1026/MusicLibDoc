package app

// 视图投影：把曲库对象裁剪成前端可见字段（脱敏 + 骨架）。
// 对外只暴露类型化视图（LibraryView / AlbumView / TrackView），map[string]any 只在本文件
// 内部和扫描层缓存之间流转；JSON 写出仍以 raw 快照为准，保持前端协议不变。

import (
	"path"
	"regexp"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

// TrackForViewer 去掉普通飞牛访客不应看到的绝对路径。
// 曲库字段是内部记录，viewer 只需要展示标题/歌手/专辑/状态，不需要部署目录结构。
func TrackForViewer(t model.Track) TrackView {
	return trackViewFromObj(trackForViewerObj(t.Obj()))
}

func trackForViewerObj(t map[string]any) map[string]any {
	cp := core.CopyObj(t)
	for _, k := range []string{"path", "lrc_path", "album_dir", "cover_embedded_path"} {
		delete(cp, k)
	}
	// 只删顶层键不够：issues[].detail 里几乎每条诊断都带着绝对路径，
	// 访客换个字段就能把同一份目录信息读走。
	if v, ok := cp["issues"]; ok {
		cp["issues"] = maskIssues(v)
	}
	return cp
}

// absPathRe 匹配一段绝对路径（POSIX 的 /a/b/c 与 Windows 的 C:\a\b）。只用于给
// 访客输出做脱敏，不追求严格判定：宁可多遮一段，也不漏一条目录。
var absPathRe = regexp.MustCompile(`(?:[A-Za-z]:)?[\\/](?:[^\\/\s"',;:]+[\\/])*[^\\/\s"',;:]+`)

// maskPathTokens 把文本里的绝对路径换成「…/文件名」：访客看得到「哪首歌有问题」，
// 看不到服务器的目录结构。
func maskPathTokens(s string) string {
	if s == "" || !strings.ContainsAny(s, "/\\") {
		return s
	}
	return absPathRe.ReplaceAllStringFunc(s, func(m string) string {
		return "…/" + path.Base(strings.ReplaceAll(m, "\\", "/"))
	})
}

// maskIssues 逐条复制 issue 并脱敏其中的字符串字段（detail 是主犯，extra 是自由结构）。
func maskIssues(v interface{}) interface{} {
	switch list := v.(type) {
	case []map[string]any:
		out := make([]map[string]any, 0, len(list))
		for _, it := range list {
			out = append(out, maskIssue(it))
		}
		return out
	case []interface{}:
		out := make([]interface{}, 0, len(list))
		for _, it := range list {
			if o, ok := it.(map[string]any); ok {
				out = append(out, maskIssue(o))
				continue
			}
			out = append(out, it)
		}
		return out
	}
	return v
}

func maskIssue(it map[string]any) map[string]any {
	cp := core.CopyObj(it)
	for k, v := range cp {
		cp[k] = maskIssueValue(v)
	}
	return cp
}

// maskIssueValue 递归脱敏 issue 里所有字符串，包括 extra 这类自由结构。
// 之前只处理顶层字符串，extra.target_lrc / extra.backup 仍会把绝对路径带给访客。
func maskIssueValue(v interface{}) interface{} {
	switch x := v.(type) {
	case string:
		return maskPathTokens(x)
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			out[k] = maskIssueValue(e)
		}
		return out
	case map[string]string:
		out := make(map[string]string, len(x))
		for k, e := range x {
			out[k] = maskPathTokens(e)
		}
		return out
	case []map[string]any:
		out := make([]map[string]any, len(x))
		for i, e := range x {
			out[i] = maskIssue(e)
		}
		return out
	case []interface{}:
		out := make([]interface{}, len(x))
		for i, e := range x {
			out[i] = maskIssueValue(e)
		}
		return out
	case []string:
		out := make([]string, len(x))
		for i, e := range x {
			out[i] = maskPathTokens(e)
		}
		return out
	default:
		return v
	}
}

// viewerAlbumObj 复制专辑视图并去掉部署目录。只复制单层字段，不能直接改缓存对象。
func viewerAlbumObj(a map[string]any) map[string]any {
	cp := core.CopyObj(a)
	delete(cp, "dir")
	delete(cp, "path")
	// 专辑视图里嵌着整份曲目列表时同样要脱敏，否则 /api/library 换个字段
	// 就能拿到路径。
	if v, ok := cp["tracks"]; ok {
		cp["tracks"] = tracksForViewer(v)
	}
	return cp
}

// tracksForViewer 把专辑内嵌的曲目逐条走访客脱敏；未知类型原样返回。
func tracksForViewer(v interface{}) interface{} {
	switch list := v.(type) {
	case []map[string]any:
		out := make([]map[string]any, 0, len(list))
		for _, t := range list {
			out = append(out, trackForViewerObj(t))
		}
		return out
	case []interface{}:
		out := make([]interface{}, 0, len(list))
		for _, it := range list {
			if t, ok := it.(map[string]any); ok {
				out = append(out, trackForViewerObj(t))
				continue
			}
			out = append(out, it)
		}
		return out
	}
	return v
}

// viewerAlbums 按列表的类型（[]map[string]any / []interface{}）逐个脱敏；未知类型原样返回。
func viewerAlbums(v interface{}) interface{} {
	switch list := v.(type) {
	case []map[string]any:
		out := make([]map[string]any, 0, len(list))
		for _, a := range list {
			out = append(out, viewerAlbumObj(a))
		}
		return out
	case []interface{}:
		out := make([]interface{}, 0, len(list))
		for _, it := range list {
			if a, ok := it.(map[string]any); ok {
				out = append(out, viewerAlbumObj(a))
			} else {
				out = append(out, it)
			}
		}
		return out
	}
	return v
}

func viewerOrphans(v interface{}) interface{} {
	switch list := v.(type) {
	case []map[string]any:
		out := make([]map[string]any, 0, len(list))
		for _, o := range list {
			cp := core.CopyObj(o)
			delete(cp, "path")
			out = append(out, cp)
		}
		return out
	case []interface{}:
		out := make([]interface{}, 0, len(list))
		for _, it := range list {
			if o, ok := it.(map[string]any); ok {
				cp := core.CopyObj(o)
				delete(cp, "path")
				out = append(out, cp)
			} else {
				out = append(out, it)
			}
		}
		return out
	}
	return v
}

// libraryForViewerObj 去掉只读访客不应看到的绝对路径。专辑在 /api/library
// 的 albums 和 artists[].albums 各有一份，两处都要脱敏，否则换条路径就能拿到目录。
func libraryForViewerObj(lib map[string]any) map[string]any {
	cp := core.CopyObj(lib)
	if cp == nil {
		return nil
	}
	cp["albums"] = viewerAlbums(cp["albums"])
	cp["orphans"] = viewerOrphans(cp["orphans"])
	switch artists := cp["artists"].(type) {
	case []map[string]any:
		out := make([]map[string]any, 0, len(artists))
		for _, a := range artists {
			ac := core.CopyObj(a)
			ac["albums"] = viewerAlbums(ac["albums"])
			out = append(out, ac)
		}
		cp["artists"] = out
	case []interface{}:
		out := make([]interface{}, 0, len(artists))
		for _, it := range artists {
			if a, ok := it.(map[string]any); ok {
				ac := core.CopyObj(a)
				ac["albums"] = viewerAlbums(ac["albums"])
				out = append(out, ac)
			} else {
				out = append(out, it)
			}
		}
		cp["artists"] = out
	}
	return cp
}

// viewerSkeletonObj 同时做「只读访客脱敏」和「骨架剥离曲目」，一次复制完成。
// 以前先 libraryForViewer 复制整份曲库（每张专辑都复制一遍），再 Skeleton
// 又逐张专辑复制一遍，大库首屏要多付一整轮对象分配。
func viewerSkeletonObj(lib map[string]any) map[string]any {
	if lib == nil {
		return nil
	}
	out := core.CopyObj(lib)
	// 专辑骨架按 id 也能被艺人名下的同一张专辑复用，所以索引要跨两段共享。
	byID := map[string]map[string]any{}
	if sk, ok := skeletonAlbums(lib["albums"], byID); ok {
		out["albums"] = sk
	}
	if sk, ok := skeletonArtists(lib["artists"], byID); ok {
		out["artists"] = sk
	}
	if v, ok := lib["orphans"]; ok {
		out["orphans"] = viewerOrphans(v)
	}
	return out
}

// skeletonAlbum 去掉本地路径与曲目，只留列表页需要的字段。
func skeletonAlbum(a map[string]any) map[string]any {
	c := core.CopyObj(a)
	delete(c, "dir")
	delete(c, "path")
	delete(c, "tracks")
	return c
}

// skeletonAlbums 复制专辑列表并回填 id → 骨架 的索引（供艺人段复用同一份副本）。
// 第二个返回值表示列表类型是已知的两种之一：都不是就原样保留，不动 out["albums"]。
func skeletonAlbums(v interface{}, byID map[string]map[string]any) (interface{}, bool) {
	switch list := v.(type) {
	case []map[string]any:
		sk := make([]map[string]any, 0, len(list))
		for _, a := range list {
			c := skeletonAlbum(a)
			sk = append(sk, c)
			byID[core.Str(a["id"])] = c
		}
		return sk, true
	case []interface{}:
		sk := make([]interface{}, 0, len(list))
		for _, it := range list {
			if a, ok := it.(map[string]any); ok {
				c := skeletonAlbum(a)
				sk = append(sk, c)
				byID[core.Str(a["id"])] = c
				continue
			}
			sk = append(sk, it)
		}
		return sk, true
	}
	return nil, false
}

// skeletonArtists 复制艺人列表，名下的专辑换成已算好的骨架。
func skeletonArtists(v interface{}, byID map[string]map[string]any) (interface{}, bool) {
	switch list := v.(type) {
	case []map[string]any:
		as := make([]map[string]any, 0, len(list))
		for _, ar := range list {
			c := core.CopyObj(ar)
			c["albums"] = skeletonArtistAlbums(ar["albums"], byID)
			as = append(as, c)
		}
		return as, true
	case []interface{}:
		as := make([]interface{}, 0, len(list))
		for _, it := range list {
			if ar, ok := it.(map[string]any); ok {
				c := core.CopyObj(ar)
				c["albums"] = skeletonArtistAlbums(ar["albums"], byID)
				as = append(as, c)
				continue
			}
			as = append(as, it)
		}
		return as, true
	}
	return nil, false
}

// skeletonArtistAlbums 把艺人名下的专辑换成骨架：索引里已有就直接复用，
// 索引里没有（例如只出现在艺人子树里的专辑）就地剥一份。
func skeletonArtistAlbums(v interface{}, byID map[string]map[string]any) interface{} {
	switch list := v.(type) {
	case []map[string]any:
		res := make([]map[string]any, 0, len(list))
		for _, al := range list {
			if c, ok := byID[core.Str(al["id"])]; ok {
				res = append(res, c)
				continue
			}
			res = append(res, skeletonAlbum(al))
		}
		return res
	case []interface{}:
		res := make([]interface{}, 0, len(list))
		for _, it := range list {
			if al, ok := it.(map[string]any); ok {
				if c, hit := byID[core.Str(al["id"])]; hit {
					res = append(res, c)
					continue
				}
				res = append(res, skeletonAlbum(al))
				continue
			}
			res = append(res, it)
		}
		return res
	}
	return v
}

// skeletonObj 返回曲库视图的「专辑骨架」：结构完全一致，只把每张专辑的
// tracks（曲目明细视图）剥掉。albums 和 artists[].albums 引用的是同一批
// map，不能原地删键，必须逐层复制，避免破坏缓存里的完整视图。
func skeletonObj(lib map[string]any) map[string]any {
	if lib == nil {
		return nil
	}
	out := core.CopyObj(lib)
	albums, _ := lib["albums"].([]map[string]any)
	byID := make(map[string]map[string]any, len(albums))
	if _, ok := lib["albums"]; ok {
		sk := make([]map[string]any, 0, len(albums))
		for _, a := range albums {
			c := core.CopyObj(a)
			delete(c, "tracks")
			sk = append(sk, c)
			byID[core.Str(a["id"])] = c
		}
		out["albums"] = sk
	}
	artists, _ := lib["artists"].([]map[string]any)
	if _, ok := lib["artists"]; ok {
		as := make([]map[string]any, 0, len(artists))
		for _, ar := range artists {
			c := core.CopyObj(ar)
			if list, ok := ar["albums"].([]map[string]any); ok {
				sub := make([]map[string]any, 0, len(list))
				for _, al := range list {
					if s, ok := byID[core.Str(al["id"])]; ok {
						sub = append(sub, s)
						continue
					}
					x := core.CopyObj(al)
					delete(x, "tracks")
					sub = append(sub, x)
				}
				c["albums"] = sub
			}
			as = append(as, c)
		}
		out["artists"] = as
	}
	return out
}

// albumByIDObj 从完整曲库视图里取一张专辑（带 tracks）。骨架版没有曲目，
// 所以按 id 补齐时直接读完整视图，不重新计算。
func albumByIDObj(lib map[string]any, id string) map[string]any {
	albums, _ := lib["albums"].([]map[string]any)
	for _, a := range albums {
		if core.Str(a["id"]) == id {
			return a
		}
	}
	return nil
}
