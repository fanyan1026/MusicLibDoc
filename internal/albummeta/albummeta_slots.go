package albummeta

import (
	"github.com/fanyan1026/MusicLibDoc/internal/albumslot"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

// TrackSlot 是本地曲目对齐到的平台曲目槽位（兼容别名）。
type TrackSlot = albumslot.TrackSlot

// TrackSlotMap 保留专辑包出口，槽位映射算法在 internal/albumslot。
func TrackSlotMap(tracks []model.Track, meta model.Album) (map[string]TrackSlot, string) {
	return albumslot.TrackSlotMap(tracks, meta)
}
