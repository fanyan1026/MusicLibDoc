package scan

import (
	"github.com/fanyan1026/MusicLibDoc/internal/coverlib"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

// 封面 URL 与旧库封面引用批写已迁至 internal/coverlib；这里保留扫描流程与测试包装。

type legacyCoverRefBatch = coverlib.RefBatch

func NewCoverRefBatch() *coverlib.RefBatch { return coverlib.NewRefBatch() }

func newLegacyCoverRefBatch() *legacyCoverRefBatch { return coverlib.NewRefBatch() }

func CoverURL(albumID, dir string, top bool, tracks []model.Track) string {
	return coverlib.CoverURL(albumID, dir, top, tracks)
}

func coverURLForTracks(albumID, dir string, top bool, tracks []model.Track, refs *legacyCoverRefBatch) string {
	return coverlib.CoverURLForTracks(albumID, dir, top, tracks, refs)
}

func CoverFromEmbedded(tracks []model.Track) string {
	return coverlib.CoverFromEmbedded(tracks)
}

func coverFromEmbeddedTracks(tracks []model.Track, refs *legacyCoverRefBatch) string {
	return coverlib.CoverFromEmbeddedTracks(tracks, refs)
}

func coverRefWritable(rec model.Track, path string) bool { return coverlib.RefWritable(rec, path) }
