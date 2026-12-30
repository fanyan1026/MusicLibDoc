package app

// 专辑匹配元数据写入用例：保存人工选的专辑信息、取消专辑匹配。

import "github.com/fanyan1026/MusicLibDoc/internal/albummeta"

// AlbumNameInput 是专辑匹配弹窗提交的领域输入。
type AlbumNameInput = albummeta.AlbumNameInput

// SaveAlbumName 按人工选中的版本生成并保存专辑元数据。
func (s *TracksService) SaveAlbumName(albumID string, in AlbumNameInput) error {
	return albummeta.SaveAlbumMeta(albumID, albummeta.BuildAlbumNameMeta(in))
}

// UnmatchAlbums 删除指定专辑的匹配元数据，使它们回到未匹配状态。
func (s *TracksService) UnmatchAlbums(ids []string) error {
	return albummeta.DeleteAlbumMeta(ids...)
}
