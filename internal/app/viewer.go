package app

// 视图投影：把曲库对象裁剪成前端可见字段（脱敏 + 骨架）。
// 从 httpapi 搬过来，让「HTTP 协议」和「下发给谁看什么」分开；
// httpapi 里保留同名薄壳函数，老调用点和测试不用改。

import (
	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

// TrackForViewer 去掉普通飞牛访客不应看到的绝对路径。
// 曲库字段是内部记录，viewer 只需要展示标题/歌手/专辑/状态，不需要部署目录结构。
func TrackForViewer(t core.Obj) core.Obj {
	cp := core.CopyObj(t)
	for _, k := range []string{"path", "lrc_path", "album_dir", "cover_embedded_path"} {
		delete(cp, k)
	}
	return cp
}

// ViewerAlbum 复制专辑视图并去掉部署目录。只复制单层字段，不能直接改缓存对象。
func ViewerAlbum(a core.Obj) core.Obj {
	cp := core.CopyObj(a)
	delete(cp, "dir")
	delete(cp, "path")
	return cp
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
