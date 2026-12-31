package app

// 整理标签写入后的曲库索引同步：按文件当前标签重建记录，并在专辑名/专辑艺人
// 变化时重算 album_id、迁移专辑元数据。重读标签由调用方注入（避免 app 依赖 jobs）。

import (
	"path/filepath"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

func (s *OrganizeService) SyncLibraryIndexAfterOrganizeTag(src string, recheck func(model.Track) model.Track) error {
	var cur model.Track
	found := false
	srcClean := filepath.Clean(src)
	repo := s.repo()
	repo.Each(func(t model.Track) {
		if !found && filepath.Clean(t.Path) == srcClean {
			cur, found = t.Clone(), true
		}
	})
	if !found {
		// 账本命中但曲库索引里没有（文件刚移入、还没扫描）：没有可同步的记录。
		return nil
	}
	fresh := recheck(cur)
	freshList := []model.Track{fresh}
	albumUpdates := recomputeAlbumGroupsWithRepo(repo, freshList)
	fresh = freshList[0]
	saveRecs, saveBases := appendAlbumRecomputeExtras([]model.Track{fresh}, []model.Track{cur}, albumUpdates)
	if err := repo.SaveTracks(saveRecs, saveBases); err != nil {
		return err
	}
	if len(albumUpdates.Reid) > 0 {
		migrateAlbumMetaAfterReidWithRepo(repo, albumUpdates.Reid, fresh.Album, fresh.AlbumArtist != cur.AlbumArtist, saveRecs)
	}
	return nil
}
