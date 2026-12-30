package scan

import "github.com/fanyan1026/MusicLibDoc/internal/model"

// 视图构建已迁至 app；这里保留扫描/领域数据辅助函数的只读导出入口。

func RenameAudioOn() bool { return renameAudioOn() }

func IssueLabel(code string) string { return issueLabels[code] }

func SplitDisc(name string) (string, int) { return splitDisc(name) }

func LoadArtistAliasMap() map[string]string { return loadArtistAliasMap() }

func ShortHash(s string) string { return shortHash(s) }

func IsSingleAlbum(first model.Track, trackCount int) bool { return isSingleAlbum(first, trackCount) }

func ParseArtist(raw string) ArtistInfo { return parseArtist(raw) }

func CanonicalArtistName(name string, aliases map[string]string) string {
	return canonicalArtistName(name, aliases)
}

func LooksLikeAlbumAsArtist(tag, albumDir string) bool { return looksLikeAlbumAsArtist(tag, albumDir) }

func InferArtistFromAlbumDir(albumDir string) string { return inferArtistFromAlbumDir(albumDir) }

func StripAlbumFallbackMarker(s string) string { return stripAlbumFallbackMarker(s) }

// CoverRefBatch 暴露旧库封面引用批写句柄给 app 视图构建使用。
type CoverRefBatch = legacyCoverRefBatch

func NewCoverRefBatch() *CoverRefBatch { return newLegacyCoverRefBatch() }

func CoverURLForTracks(albumID, dir string, top bool, tracks []model.Track, refs *CoverRefBatch) string {
	return coverURLForTracks(albumID, dir, top, tracks, refs)
}

func (b *legacyCoverRefBatch) Flush() { b.flush() }

func (b *legacyCoverRefBatch) Release() { b.release() }
