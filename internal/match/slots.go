package match

import (
	"github.com/fanyan1026/MusicLibDoc/internal/albumslot"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

// defaultTrackSlotMap 把匹配层的专辑元数据转成 model.Album 后调用槽位算法，
// 再把算法槽位转成匹配层 Slot，保持既有匹配判定与输出不变。
func defaultTrackSlotMap(tracks []model.Track, meta AlbumMeta) (map[string]*Slot, string) {
	songs := make([]interface{}, len(meta.Songs))
	for i, s := range meta.Songs {
		songs[i] = s
	}
	songsMeta := make([]interface{}, 0, len(meta.SongsMeta))
	for _, s := range meta.SongsMeta {
		songsMeta = append(songsMeta, map[string]any{"id": s.ID, "name": s.Name, "duration": s.Duration})
	}
	album := model.Album{
		Name: meta.Name, Artist: meta.Artist, Source: meta.Source, PlatformID: meta.ID, Manual: meta.Manual,
		Extra: map[string]any{"state": meta.State, "songs": songs, "songs_meta": songsMeta},
	}
	slots, kind := albumslot.TrackSlotMap(tracks, album)
	out := make(map[string]*Slot, len(slots))
	for id, s := range slots {
		slot := Slot{No: s.No, Title: s.Title, SongID: s.SongID, Duration: s.Duration, How: s.How}
		out[id] = &slot
	}
	return out, kind
}
