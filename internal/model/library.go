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

// Clone 返回专辑记录的深拷贝，避免调用方修改 Extra/raw 时污染共享记录。
func (a Album) Clone() Album {
	c := a
	if a.Extra != nil {
		c.Extra = CloneValue(a.Extra).(map[string]any)
	}
	if a.raw != nil {
		c.raw = CloneValue(a.raw).(map[string]any)
	}
	return c
}

// SetExtra 写入未类型化字段；Extra 为 nil 时惰性初始化。
func (a *Album) SetExtra(key string, value any) {
	if a.Extra == nil {
		a.Extra = map[string]any{}
	}
	a.Extra[key] = value
}

// IsEmpty 表示专辑记录不含任何可持久化字段。
func (a Album) IsEmpty() bool {
	if a.Name != "" || a.Artist != "" || a.Year != 0 || a.Source != "" || a.PlatformID != "" ||
		a.Manual || a.TagLocked || a.TagLockReason != "" || a.UpdatedAt != 0 {
		return false
	}
	return len(a.Extra) == 0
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
		out[id] = albumFromObj(CloneValue(a.objExact()).(map[string]any))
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
