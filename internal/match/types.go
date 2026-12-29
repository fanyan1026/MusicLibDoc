package match

// 匹配层使用的类型化视图：曲目直接用 model.Track，专辑记录经 AlbumMeta 提取
// 匹配/预览真正需要的字段，槽位对齐结果用 Slot 表示，不再在导出接口上传 raw map。

import (
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

// AlbumMeta 是匹配/预览需要的专辑元数据视图。
type AlbumMeta struct {
	ID        string
	Source    string
	Name      string
	Artist    string
	Manual    bool
	State     string
	Songs     []string
	SongsMeta []core.SongMeta
}

// Slot 是本地曲目在平台曲目表里的槽位。
type Slot struct {
	No       int
	Title    string
	SongID   string
	Duration float64
	How      string
}

// albumMetaFromAlbum 从 typed 专辑记录中提取匹配所需字段。songs/songs_meta/state
// 目前仍存放在 Album.Extra（专辑记录 codec 的兼容字段），在边界处收敛成类型化视图。
func albumMetaFromAlbum(a model.Album) AlbumMeta {
	return AlbumMeta{
		ID:        a.PlatformID,
		Source:    a.Source,
		Name:      a.Name,
		Artist:    a.Artist,
		Manual:    a.Manual,
		State:     core.Str(a.Extra["state"]),
		Songs:     stringsOfList(a.Extra["songs"]),
		SongsMeta: songMetasOfList(a.Extra["songs_meta"]),
	}
}

func stringsOfList(v any) []string {
	switch list := v.(type) {
	case []string:
		return append([]string(nil), list...)
	case []interface{}:
		out := make([]string, 0, len(list))
		for _, x := range list {
			out = append(out, core.Str(x))
		}
		return out
	default:
		return nil
	}
}

func songMetasOfList(v any) []core.SongMeta {
	switch list := v.(type) {
	case []core.SongMeta:
		return append([]core.SongMeta(nil), list...)
	case []interface{}:
		out := make([]core.SongMeta, 0, len(list))
		for _, x := range list {
			if m, ok := x.(map[string]any); ok {
				out = append(out, core.SongMeta{
					ID:       core.Str(m["id"]),
					Name:     core.Str(m["name"]),
					Duration: core.NumOr(m["duration"], 0),
				})
			}
		}
		return out
	case []map[string]any:
		out := make([]core.SongMeta, 0, len(list))
		for _, m := range list {
			out = append(out, core.SongMeta{
				ID:       core.Str(m["id"]),
				Name:     core.Str(m["name"]),
				Duration: core.NumOr(m["duration"], 0),
			})
		}
		return out
	default:
		return nil
	}
}
