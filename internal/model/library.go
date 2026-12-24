package model

import (
	"sort"
	"strconv"
	"strings"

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
	Stats     map[string]any
	Orphans   []string
	Updated   int64
	Rev       int64
	Extra     map[string]any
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
	Extra         map[string]any
	raw           map[string]any
}

// AlbumMetaFields 是专辑元数据编辑/清理流程中的字段集合。专辑元数据包含
// 平台刮削写入的动态字段，暂不做固定 struct；命名类型只收口业务层公开边界，
// 底层仍保持 map 的字段保真与旧数据无损往返。
type AlbumMetaFields map[string]any

// LibraryFromObj 把整库 map 转成类型化快照；未知顶层键进 Extra。
func LibraryFromObj(o map[string]any) *Library {
	lib := &Library{Extra: map[string]any{}}
	for k, v := range o {
		switch k {
		case "tracks":
			lib.Tracks = tracksFromIndex(v)
		case "albums":
			lib.Albums = albumsFromIndex(v)
		case "album_meta":
			lib.AlbumMeta = albumsFromIndex(v)
		case "stats":
			if m, ok := v.(map[string]any); ok {
				lib.Stats = core.CopyObj(m)
			} else {
				lib.Extra[k] = v
			}
		case "orphans":
			lib.Orphans = OrphansFromAny(v)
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
	tbl, ok := v.(map[string]any)
	if !ok {
		return nil
	}
	out := make(map[string]Track, len(tbl))
	for key, rv := range tbl {
		rec, ok := rv.(map[string]any)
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
	tbl, ok := v.(map[string]any)
	if !ok {
		return nil
	}
	out := make(map[string]Album, len(tbl))
	for id, rv := range tbl {
		rec, ok := rv.(map[string]any)
		if !ok {
			out[id] = Album{raw: map[string]any{}}
			continue
		}
		out[id] = AlbumFromObj(rec)
	}
	return out
}

// AlbumFromObj 把一条专辑元数据记录转成 Album；未知字段进 Extra。
func AlbumFromObj(o map[string]any) Album {
	a := Album{Extra: map[string]any{}, raw: core.CopyObj(o)}
	for k, v := range o {
		switch k {
		case "name":
			a.Name = core.Str(v)
		case "artist":
			a.Artist = core.Str(v)
		case "year":
			// 历史库里有把年份存成字符串的记录（"2005"）；能解析成数字的
			// 归一成 int，不能解析的原样留在 Extra 里，ObjExact 不能把它当 0 删掉。
			switch y := v.(type) {
			case float64, float32, int, int64, int32, uint, uint64, uint32:
				a.Year = int(core.NumOr(y, 0))
			case string:
				if n, err := strconv.Atoi(strings.TrimSpace(y)); err == nil {
					a.Year = n
				} else if s := strings.TrimSpace(y); s != "" {
					a.Extra["year"] = v
				}
			default:
				a.Year = int(core.NumOr(v, 0))
			}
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
func (a Album) Obj() map[string]any {
	o := map[string]any{}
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

// ObjExact 与 Obj 的区别是：类型化字段被清空时，同时删除 raw 里的旧键。
// Obj 保留 raw 是为了兼容历史调用方；typed 写回需要清空字段的场景必须走这个入口，
// 否则把 Manual/TagLocked 改回 false 或清空 Year 时旧值会从 raw 重新出现。
func (a Album) ObjExact() map[string]any {
	o := a.Obj()
	put := func(k string, v any) {
		if v == nil || core.Str(v) == "" {
			delete(o, k)
		}
	}
	put("name", a.Name)
	put("artist", a.Artist)
	put("source", a.Source)
	put("id", a.PlatformID)
	put("tag_lock_reason", a.TagLockReason)
	if a.Year == 0 {
		// 无法解析的历史字符串年份保存在 Extra 里，不能被清空动作误删。
		if _, keep := a.Extra["year"]; !keep {
			delete(o, "year")
		}
	}
	if !a.Manual {
		delete(o, "manual")
	}
	if !a.TagLocked {
		delete(o, "tag_locked")
	}
	if a.UpdatedAt == 0 {
		delete(o, "ts")
	}
	return o
}

// Obj 把整库快照转回 map 形式（JSON/SQLite codec 边界使用）。
func (l *Library) Obj() map[string]any {
	if l == nil {
		return nil
	}
	out := map[string]any{}
	for k, v := range l.Extra {
		out[k] = v
	}
	tracks := make(map[string]any, len(l.Tracks))
	for key, t := range l.Tracks {
		// ObjExact 在保留 Extra/未知字段的同时，清掉 typed 已置空的旧 raw 键，
		// 避免整库 JSON 落盘时旧值复活。
		tracks[key] = t.ObjExact()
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

func albumsToIndex(tbl map[string]Album) map[string]any {
	out := make(map[string]any, len(tbl))
	for id, a := range tbl {
		out[id] = a.ObjExact()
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

// TrackList 返回按曲目 ID 排序的 typed 曲目列表；nil 快照返回 nil。
// 返回的元素是浅拷贝：Extra/Verify/Issues 等可变容器仍与快照共享，
// 调用方需要修改曲目时必须先调用 Track.Clone()。
func (l *Library) TrackList() []Track {
	if l == nil || len(l.Tracks) == 0 {
		return nil
	}
	out := make([]Track, 0, len(l.Tracks))
	for _, t := range l.Tracks {
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Clone 返回整库快照的深拷贝：对外快照、写失败回滚与 JSON 回退模式都要
// 脱离活库单独持有一份，不能共享任何可变容器。
func (l *Library) Clone() *Library {
	if l == nil {
		return nil
	}
	out := &Library{Updated: l.Updated, Rev: l.Rev}
	if l.Tracks != nil {
		out.Tracks = make(map[string]Track, len(l.Tracks))
		for k, t := range l.Tracks {
			out.Tracks[k] = t.Clone()
		}
	}
	if l.Albums != nil {
		out.Albums = cloneAlbumMap(l.Albums)
	}
	if l.AlbumMeta != nil {
		out.AlbumMeta = cloneAlbumMap(l.AlbumMeta)
	}
	if l.Stats != nil {
		out.Stats = CloneValue(l.Stats).(map[string]any)
	}
	if l.Orphans != nil {
		out.Orphans = append([]string(nil), l.Orphans...)
	}
	if l.Extra != nil {
		out.Extra = CloneValue(l.Extra).(map[string]any)
	}
	return out
}

func cloneAlbumMap(src map[string]Album) map[string]Album {
	out := make(map[string]Album, len(src))
	for id, a := range src {
		out[id] = AlbumFromObj(CloneValue(a.ObjExact()).(map[string]any))
	}
	return out
}

// CloneValue 深拷贝曲库记录里的可变容器。记录中混着 Obj、[]interface{}、
// []Obj、[]string 等类型，写盘失败回滚、变更集落库都必须脱离调用方持有
// 的原始对象，不能只拷顶层 map。
func CloneValue(v interface{}) interface{} {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, item := range x {
			out[k] = CloneValue(item)
		}
		return out
	case []interface{}:
		out := make([]interface{}, len(x))
		for i, item := range x {
			out[i] = CloneValue(item)
		}
		return out
	case []map[string]any:
		out := make([]map[string]any, len(x))
		for i, item := range x {
			out[i] = CloneValue(item).(map[string]any)
		}
		return out
	case []string:
		out := make([]string, len(x))
		copy(out, x)
		return out
	case map[string]string:
		out := make(map[string]string, len(x))
		for k, item := range x {
			out[k] = item
		}
		return out
	default:
		return v
	}
}

// OrphansFromAny 把 orphans 顶层字段解析成字符串列表；原有空数组
// （[]interface{}{} / []string{}）保持为非 nil 空切片，保证 Obj() 回写时
// 仍然输出 "orphans": [] 而不是静默丢掉这个键。
func OrphansFromAny(v interface{}) []string {
	if out := core.ParseStringList(v); out != nil {
		return out
	}
	switch v.(type) {
	case []interface{}, []string:
		return []string{}
	}
	return nil
}
