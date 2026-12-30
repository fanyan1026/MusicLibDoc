package scan

import (
	"github.com/fanyan1026/MusicLibDoc/internal/artistmeta"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

// 歌手解析与专辑分组元数据的实现已迁至 internal/artistmeta；这里保留扫描包
// 内部与测试使用的薄兼容入口。

type ArtistInfo = artistmeta.ArtistInfo

type AlbumGroupInfo = artistmeta.AlbumGroupInfo

func parseArtist(raw string) ArtistInfo { return artistmeta.Parse(raw) }

func ArtistNormKey(s string) string { return artistmeta.NormKey(s) }

func builtinArtistAliases() map[string]string { return artistmeta.BuiltinAliases() }

func loadArtistAliasMap() map[string]string { return artistmeta.LoadAliasMap() }

func ArtistMainOf(raw string) string { return artistmeta.MainOf(raw) }

func ArtistFeatOf(raw string) []string { return artistmeta.FeatOf(raw) }

func canonicalArtistName(name string, aliases map[string]string) string {
	return artistmeta.CanonicalName(name, aliases)
}

func AlbumArtistOf(tracks []model.Track, aliases map[string]string) ArtistInfo {
	return artistmeta.AlbumArtistOf(tracks, aliases)
}

func NormalizeFallbackAlbumNames(tracks []model.Track) {
	artistmeta.NormalizeFallbackAlbumNames(tracks)
}

func AlbumDirOf(t model.Track) string { return artistmeta.AlbumDirOf(t) }

func assignAlbumArtistsMark(tracks []model.Track, mark func(id string)) {
	artistmeta.AssignAlbumArtistsMark(tracks, mark)
}

func AlbumGroupInfoOf(items []model.Track) AlbumGroupInfo {
	return artistmeta.AlbumGroupInfoOf(items)
}
