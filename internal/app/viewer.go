package app

// 视图投影：把曲库对象裁剪成前端可见字段（脱敏 + 骨架）。
// 从 httpapi 搬过来，让「HTTP 协议」和「下发给谁看什么」分开；
// httpapi 里保留同名薄壳函数，老调用点和测试不用改。

import (
	"path"
	"regexp"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

// TrackForViewer 去掉普通飞牛访客不应看到的绝对路径。
// 曲库字段是内部记录，viewer 只需要展示标题/歌手/专辑/状态，不需要部署目录结构。
func TrackForViewer(t core.Obj) core.Obj {
	cp := core.CopyObj(t)
	for _, k := range []string{"path", "lrc_path", "album_dir", "cover_embedded_path"} {
		delete(cp, k)
	}
	// 只删顶层键不够：issues[].detail 里几乎每条诊断都带着绝对路径，
	// 访客换个字段就能把同一份目录信息读走（r23 P2-06）。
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
	case []core.Obj:
		out := make([]core.Obj, 0, len(list))
		for _, it := range list {
			out = append(out, maskIssue(it))
		}
		return out
	case []interface{}:
		out := make([]interface{}, 0, len(list))
		for _, it := range list {
			if o, ok := it.(core.Obj); ok {
				out = append(out, maskIssue(o))
				continue
			}
			out = append(out, it)
		}
		return out
	}
	return v
}

func maskIssue(it core.Obj) core.Obj {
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
	case core.Obj:
		out := make(core.Obj, len(x))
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
	case []core.Obj:
		out := make([]core.Obj, len(x))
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

// ViewerAlbum 复制专辑视图并去掉部署目录。只复制单层字段，不能直接改缓存对象。
func ViewerAlbum(a core.Obj) core.Obj {
	cp := core.CopyObj(a)
	delete(cp, "dir")
	delete(cp, "path")
	// 专辑视图里嵌着整份曲目列表时同样要脱敏，否则 /api/library 换个字段
	// 就能拿到路径（r23 P2-06）。
	if v, ok := cp["tracks"]; ok {
		cp["tracks"] = tracksForViewer(v)
	}
	return cp
}

// tracksForViewer 把专辑内嵌的曲目逐条走 TrackForViewer；未知类型原样返回。
func tracksForViewer(v interface{}) interface{} {
	switch list := v.(type) {
	case []core.Obj:
		out := make([]core.Obj, 0, len(list))
		for _, t := range list {
			out = append(out, TrackForViewer(t))
		}
		return out
	case []interface{}:
		out := make([]interface{}, 0, len(list))
		for _, it := range list {
			if t, ok := it.(core.Obj); ok {
				out = append(out, TrackForViewer(t))
				continue
			}
			out = append(out, it)
		}
		return out
	}
	return v
}

// ViewerAlbums 按列表的类型（[]core.Obj / []interface{}）逐个脱敏；未知类型原样返回。
func ViewerAlbums(v interface{}) interface{} {
	switch list := v.(type) {
	case []core.Obj:
		out := make([]core.Obj, 0, len(list))
		for _, a := range list {
			out = append(out, ViewerAlbum(a))
		}
		return out
	case []interface{}:
		out := make([]interface{}, 0, len(list))
		for _, it := range list {
			if a, ok := it.(core.Obj); ok {
				out = append(out, ViewerAlbum(a))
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
	case []core.Obj:
		out := make([]core.Obj, 0, len(list))
		for _, o := range list {
			cp := core.CopyObj(o)
			delete(cp, "path")
			out = append(out, cp)
		}
		return out
	case []interface{}:
		out := make([]interface{}, 0, len(list))
		for _, it := range list {
			if o, ok := it.(core.Obj); ok {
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

// LibraryForViewer 去掉只读访客不应看到的绝对路径。专辑在 /api/library
// 的 albums 和 artists[].albums 各有一份，两处都要脱敏，否则换条路径就能拿到目录。
func LibraryForViewer(lib core.Obj) core.Obj {
	cp := core.CopyObj(lib)
	cp["albums"] = ViewerAlbums(cp["albums"])
	cp["orphans"] = viewerOrphans(cp["orphans"])
	switch artists := cp["artists"].(type) {
	case []core.Obj:
		out := make([]core.Obj, 0, len(artists))
		for _, a := range artists {
			ac := core.CopyObj(a)
			ac["albums"] = ViewerAlbums(ac["albums"])
			out = append(out, ac)
		}
		cp["artists"] = out
	case []interface{}:
		out := make([]interface{}, 0, len(artists))
		for _, it := range artists {
			if a, ok := it.(core.Obj); ok {
				ac := core.CopyObj(a)
				ac["albums"] = ViewerAlbums(ac["albums"])
				out = append(out, ac)
			} else {
				out = append(out, it)
			}
		}
		cp["artists"] = out
	}
	return cp
}

// ViewerSkeleton 同时做「只读访客脱敏」和「骨架剥离曲目」，一次复制完成。
// 以前先 libraryForViewer 复制整份曲库（每张专辑都复制一遍），再 Skeleton
// 又逐张专辑复制一遍，大库首屏要多付一整轮对象分配。
func ViewerSkeleton(lib core.Obj) core.Obj {
	if lib == nil {
		return nil
	}
	out := core.CopyObj(lib)
	// 专辑骨架按 id 也能被艺人名下的同一张专辑复用，所以索引要跨两段共享。
	byID := map[string]core.Obj{}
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
func skeletonAlbum(a core.Obj) core.Obj {
	c := core.CopyObj(a)
	delete(c, "dir")
	delete(c, "path")
	delete(c, "tracks")
	return c
}

// skeletonAlbums 复制专辑列表并回填 id → 骨架 的索引（供艺人段复用同一份副本）。
// 第二个返回值表示列表类型是已知的两种之一：都不是就原样保留，不动 out["albums"]。
func skeletonAlbums(v interface{}, byID map[string]core.Obj) (interface{}, bool) {
	switch list := v.(type) {
	case []core.Obj:
		sk := make([]core.Obj, 0, len(list))
		for _, a := range list {
			c := skeletonAlbum(a)
			sk = append(sk, c)
			byID[core.Str(a["id"])] = c
		}
		return sk, true
	case []interface{}:
		sk := make([]interface{}, 0, len(list))
		for _, it := range list {
			if a, ok := it.(core.Obj); ok {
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
func skeletonArtists(v interface{}, byID map[string]core.Obj) (interface{}, bool) {
	switch list := v.(type) {
	case []core.Obj:
		as := make([]core.Obj, 0, len(list))
		for _, ar := range list {
			c := core.CopyObj(ar)
			c["albums"] = skeletonArtistAlbums(ar["albums"], byID)
			as = append(as, c)
		}
		return as, true
	case []interface{}:
		as := make([]interface{}, 0, len(list))
		for _, it := range list {
			if ar, ok := it.(core.Obj); ok {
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
func skeletonArtistAlbums(v interface{}, byID map[string]core.Obj) interface{} {
	switch list := v.(type) {
	case []core.Obj:
		res := make([]core.Obj, 0, len(list))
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
			if al, ok := it.(core.Obj); ok {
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
