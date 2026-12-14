package httpapi

// 视图投影：把曲库对象裁剪成前端可见字段（含精简骨架）。
import (
	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

// trackForViewer 去掉普通飞牛访客不应看到的绝对路径。
// 曲库字段是内部记录，viewer 只需要展示标题/歌手/专辑/状态，不需要部署目录结构。
func trackForViewer(t core.Obj) core.Obj {
	cp := core.CopyObj(t)
	for _, k := range []string{"path", "lrc_path", "album_dir", "cover_embedded_path"} {
		delete(cp, k)
	}
	return cp
}

// viewerAlbum 复制专辑视图并去掉部署目录。只复制单层字段，不能直接改缓存对象。
func viewerAlbum(a core.Obj) core.Obj {
	cp := core.CopyObj(a)
	delete(cp, "dir")
	delete(cp, "path")
	return cp
}
func viewerAlbums(v interface{}) interface{} {
	switch list := v.(type) {
	case []core.Obj:
		out := make([]core.Obj, 0, len(list))
		for _, a := range list {
			out = append(out, viewerAlbum(a))
		}
		return out
	case []interface{}:
		out := make([]interface{}, 0, len(list))
		for _, it := range list {
			if a, ok := it.(core.Obj); ok {
				out = append(out, viewerAlbum(a))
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

// libraryForViewer 去掉只读访客不应看到的绝对路径。专辑在 /api/library
// 的 albums 和 artists[].albums 各有一份，两处都要脱敏，否则换条路径就能拿到目录。
func libraryForViewer(lib core.Obj) core.Obj {
	cp := core.CopyObj(lib)
	cp["albums"] = viewerAlbums(cp["albums"])
	cp["orphans"] = viewerOrphans(cp["orphans"])
	switch artists := cp["artists"].(type) {
	case []core.Obj:
		out := make([]core.Obj, 0, len(artists))
		for _, a := range artists {
			ac := core.CopyObj(a)
			ac["albums"] = viewerAlbums(ac["albums"])
			out = append(out, ac)
		}
		cp["artists"] = out
	case []interface{}:
		out := make([]interface{}, 0, len(artists))
		for _, it := range artists {
			if a, ok := it.(core.Obj); ok {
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

// viewerSkeleton 同时做「只读访客脱敏」和「骨架剥离曲目」，一次复制完成。
// 以前先 libraryForViewer 复制整份曲库（每张专辑都复制一遍），再 Skeleton
// 又逐张专辑复制一遍，大库首屏要多付一整轮对象分配。
func viewerSkeleton(lib core.Obj) core.Obj {
	if lib == nil {
		return nil
	}
	out := core.CopyObj(lib)
	skel := func(a core.Obj) core.Obj {
		c := core.CopyObj(a)
		delete(c, "dir")
		delete(c, "path")
		delete(c, "tracks")
		return c
	}
	byID := map[string]core.Obj{}
	switch list := lib["albums"].(type) {
	case []core.Obj:
		sk := make([]core.Obj, 0, len(list))
		for _, a := range list {
			c := skel(a)
			sk = append(sk, c)
			byID[core.Str(a["id"])] = c
		}
		out["albums"] = sk
	case []interface{}:
		sk := make([]interface{}, 0, len(list))
		for _, it := range list {
			if a, ok := it.(core.Obj); ok {
				c := skel(a)
				sk = append(sk, c)
				byID[core.Str(a["id"])] = c
				continue
			}
			sk = append(sk, it)
		}
		out["albums"] = sk
	}
	subAlbums := func(v interface{}) interface{} {
		switch list := v.(type) {
		case []core.Obj:
			res := make([]core.Obj, 0, len(list))
			for _, al := range list {
				if c, ok := byID[core.Str(al["id"])]; ok {
					res = append(res, c)
					continue
				}
				res = append(res, skel(al))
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
					res = append(res, skel(al))
					continue
				}
				res = append(res, it)
			}
			return res
		}
		return v
	}
	switch artists := lib["artists"].(type) {
	case []core.Obj:
		as := make([]core.Obj, 0, len(artists))
		for _, ar := range artists {
			c := core.CopyObj(ar)
			c["albums"] = subAlbums(ar["albums"])
			as = append(as, c)
		}
		out["artists"] = as
	case []interface{}:
		as := make([]interface{}, 0, len(artists))
		for _, it := range artists {
			if ar, ok := it.(core.Obj); ok {
				c := core.CopyObj(ar)
				c["albums"] = subAlbums(ar["albums"])
				as = append(as, c)
				continue
			}
			as = append(as, it)
		}
		out["artists"] = as
	}
	if v, ok := lib["orphans"]; ok {
		out["orphans"] = viewerOrphans(v)
	}
	return out
}
