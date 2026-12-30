package store

import "github.com/fanyan1026/MusicLibDoc/internal/model"

// LoadAlbumMeta 返回库里的专辑规范名；兼容旧库 albums 与 Go 早期 db["album_meta"]。
// SQLite 加载出的两张表都可能非 nil（空表也会返回空 map），这里按内容合并：
// 先铺旧表，再用新表覆盖同 id，避免新表只有一条记录时丢掉旧表其余条目。
func LoadAlbumMeta() map[string]model.Album {
	m := map[string]model.Album{}
	DbRead(func(lib *model.Library) {
		for id, a := range lib.AlbumMeta {
			m[id] = a
		}
		for id, a := range lib.Albums {
			m[id] = a
		}
	})
	return m
}
