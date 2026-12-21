package model

import (
	"sort"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

// Library 是曲库整库快照（data/tracks.json / tracks.sqlite 的顶层结构）的类型化视图。
// 已知顶层字段显式建模，未知字段进 Extra，保证持久层 codec 往返不丢数据。
// tracks 按原键（通常等于曲目 id）索引，albums / album_meta 按专辑 id 索引；
// Stats / Orphans / Updated / Rev 对应同名的顶层键。
type Library struct {
	Tracks    map[string]Track
	Albums    map[string]Album
	AlbumMeta map[string]Album
	Stats     core.Obj
	Orphans   []string
	Updated   int64
	Rev       int64
	Extra     core.Obj
}

// Album 是 albums / album_meta 表里一条专辑元数据记录。
// 已知字段显式建模，其余（songs、state、版本候选等）保留在 Extra。
type Album struct {
	Name          string
	Artist        string
	Year          int
	Source        string
	PlatformID    string
	Manual        bool
	TagLocked     bool
	TagLockReason string
	UpdatedAt     int64
	Extra         core.Obj
	raw           core.Obj
}

// LibraryFromObj 把整库 map 转成类型化快照；未知顶层键进 Extra。
func LibraryFromObj(o core.Obj) *Library {
	lib := &Library{Extra: core.Obj{}}
	for k, v := range o {
		switch k {
		case "tracks":
			lib.Tracks = tracksFromIndex(v)
		case "albums":
			lib.Albums = albumsFromIndex(v)
		case "album_meta":
			lib.AlbumMeta = albumsFromIndex(v)
		case "stats":
			if m, ok := v.(core.Obj); ok {
				lib.Stats = core.CopyObj(m)
			} else {
				lib.Extra[k] = v
			}
		case "orphans":
			lib.Orphans = core.ParseStringList(v)
		case "updated":
			lib.Updated = int64(core.NumOr(v, 0))
		case "rev":
			lib.Rev = int64(core.NumOr(v, 0))
		default:
			lib.Extra[k] = v
		}
	}
	return lib
}

func tracksFromIndex(v interface{}) map[string]Track {
	tbl, ok := v.(core.Obj)
	if !ok {
		return nil
	}
	out := make(map[string]Track, len(tbl))
	for key, rv := range tbl {
		rec, ok := rv.(core.Obj)
		if !ok {
			// 结构异常条目保留为空 Track，不让 Obj() 静默丢键；
			// 正常路径在 Load 校验阶段就会拒绝这类库。
			out[key] = Track{ID: key}
			continue
		}
		out[key] = TrackFromObj(rec)
	}
	return out
}

func albumsFromIndex(v interface{}) map[string]Album {
	tbl, ok := v.(core.Obj)
	if !ok {
		return nil
	}
	out := make(map[string]Album, len(tbl))
	for id, rv := range tbl {
		rec, ok := rv.(core.Obj)
		if !ok {
			out[id] = Album{raw: core.Obj{}}
			continue
		}
		out[id] = AlbumFromObj(rec)
	}
	return out
}

// AlbumFromObj 把一条专辑元数据记录转成 Album；未知字段进 Extra。
func AlbumFromObj(o core.Obj) Album {
	a := Album{Extra: core.Obj{}, raw: core.CopyObj(o)}
	for k, v := range o {
		switch k {
		case "name":
			a.Name = core.Str(v)
		case "artist":
			a.Artist = core.Str(v)
		case "year":
			a.Year = int(core.NumOr(v, 0))
		case "source":
			a.Source = core.Str(v)
		case "id":
			a.PlatformID = core.Str(v)
		case "manual":
			a.Manual = core.Truthy(v)
		case "tag_locked":
			a.TagLocked = core.Truthy(v)
		case "tag_lock_reason":
			a.TagLockReason = core.Str(v)
		case "ts":
			a.UpdatedAt = int64(core.NumOr(v, 0))
		default:
			a.Extra[k] = v
		}
	}
	return a
}

// Obj 转回一条专辑元数据记录；Extra 先铺底，已知字段覆盖。
func (a Album) Obj() core.Obj {
	o := core.Obj{}
	if a.raw != nil {
		o = core.CopyObj(a.raw)
	}
	for k, v := range a.Extra {
		o[k] = v
	}
	putStr := func(k, v string) {
		if v != "" {
			o[k] = v
		}
	}
	putStr("name", a.Name)
	putStr("artist", a.Artist)
	putStr("source", a.Source)
	putStr("id", a.PlatformID)
	putStr("tag_lock_reason", a.TagLockReason)
	if a.Year != 0 {
		o["year"] = a.Year
	}
	if a.Manual {
		o["manual"] = true
	}
	if a.TagLocked {
		o["tag_locked"] = true
	}
	if a.UpdatedAt != 0 {
		o["ts"] = a.UpdatedAt
	}
	return o
}

// Obj 把整库快照转回 map 形式（JSON/SQLite codec 边界使用）。
func (l *Library) Obj() core.Obj {
	if l == nil {
		return nil
	}
	out := core.Obj{}
	for k, v := range l.Extra {
		out[k] = v
	}
	tracks := make(core.Obj, len(l.Tracks))
	for key, t := range l.Tracks {
		tracks[key] = t.Obj()
	}
	out["tracks"] = tracks
	if l.Albums != nil {
		out["albums"] = albumsToIndex(l.Albums)
	}
	if l.AlbumMeta != nil {
		out["album_meta"] = albumsToIndex(l.AlbumMeta)
	}
	if l.Stats != nil {
		out["stats"] = core.CopyObj(l.Stats)
	}
	if l.Orphans != nil {
		list := make([]interface{}, len(l.Orphans))
		for i, p := range l.Orphans {
			list[i] = p
		}
		out["orphans"] = list
	}
	if l.Updated != 0 {
		out["updated"] = l.Updated
	}
	if l.Rev != 0 {
		out["rev"] = l.Rev
	}
	return out
}

func albumsToIndex(tbl map[string]Album) core.Obj {
	out := make(core.Obj, len(tbl))
	for id, a := range tbl {
		out[id] = a.Obj()
	}
	return out
}

// TrackKeys 返回按 ID 字典序排好的曲目键，便于组装稳定输出（如 SQLite 落库）。
func (l *Library) TrackKeys() []string {
	if l == nil {
		return nil
	}
	keys := make([]string, 0, len(l.Tracks))
	for k := range l.Tracks {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
