package scan

import "github.com/fanyan1026/MusicLibDoc/internal/core"

// Skeleton 返回曲库视图的「专辑骨架」：结构完全一致，只把每张专辑的
// tracks（曲目明细视图）剥掉。
//
// 为什么要这份：/api/library 的响应体里专辑本身只有几十个字段，而每张
// 专辑挂着的 tracks 数组是十几到几十个对象，1442 张专辑加起来是上万个
// 对象，占了响应的绝大部分。页面首屏只需要「有哪些专辑」，曲目等用户
// 真的打开某张专辑时再按 id 单独拉（/api/library/album）。
//
// 注意 albums 和 artists[].albums 引用的是同一批 map，不能原地删键，
// 否则会把缓存里的完整视图一起破坏——所以这里逐层复制。
func Skeleton(lib core.Obj) core.Obj {
	if lib == nil {
		return nil
	}
	out := core.CopyObj(lib)

	albums, _ := lib["albums"].([]core.Obj)
	byID := make(map[string]core.Obj, len(albums))
	if _, ok := lib["albums"]; ok {
		sk := make([]core.Obj, 0, len(albums))
		for _, a := range albums {
			c := core.CopyObj(a)
			delete(c, "tracks")
			sk = append(sk, c)
			byID[core.Str(a["id"])] = c
		}
		out["albums"] = sk
	}

	artists, _ := lib["artists"].([]core.Obj)
	if _, ok := lib["artists"]; ok {
		as := make([]core.Obj, 0, len(artists))
		for _, ar := range artists {
			c := core.CopyObj(ar)
			if list, ok := ar["albums"].([]core.Obj); ok {
				sub := make([]core.Obj, 0, len(list))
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

// AlbumByID 从完整曲库视图里取一张专辑（带 tracks）。骨架版没有曲目，
// 所以按 id 补齐时直接读完整视图，不重新计算。
func AlbumByID(lib core.Obj, id string) core.Obj {
	albums, _ := lib["albums"].([]core.Obj)
	for _, a := range albums {
		if core.Str(a["id"]) == id {
			return a
		}
	}
	return nil
}
