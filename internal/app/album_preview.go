package app

// 专辑标签预览：按 album_id 收集曲目，合并专辑元数据与平台歌曲槽位，
// 输出供批量标签编辑页展示的建议标题/曲序。HTTP 只解析参数和编码响应。

import (
	"github.com/fanyan1026/MusicLibDoc/internal/albummeta"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

type AlbumTagPreviewAlbum struct {
	Name   string  `json:"name"`
	Artist string  `json:"artist"`
	Year   float64 `json:"year"`
	Source string  `json:"source"`
	ID     string  `json:"id"`
}

type AlbumTagPreviewTrack struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Title        string   `json:"title"`
	Artist       string   `json:"artist"`
	TrackNo      string   `json:"track_no"`
	SuggestNo    *float64 `json:"suggest_no,omitempty"`
	SuggestTitle *string  `json:"suggest_title,omitempty"`
	Match        *string  `json:"match,omitempty"`
}

type AlbumTagPreview struct {
	OK      bool                   `json:"ok"`
	AlbumID string                 `json:"album_id"`
	Matched bool                   `json:"matched"`
	Kind    string                 `json:"kind"`
	Album   AlbumTagPreviewAlbum   `json:"album"`
	Tracks  []AlbumTagPreviewTrack `json:"tracks"`
}

// AlbumTagPreview 返回指定专辑的标签编辑建议；专辑不存在或没有曲目时第二个返回值为 false。
func (s *TracksService) AlbumTagPreview(albumID string) (AlbumTagPreview, bool) {
	return s.AlbumTagPreviewACL(albumID, nil)
}

// AlbumTagPreviewACL 与 AlbumTagPreview 相同，但只返回 allow 返回 true 的曲目。
// HTTP 层用当前用户 ACL 过滤，避免预览接口泄露无权访问曲目的标签建议。
// 槽位匹配必须在完整专辑曲目集合上计算：先过滤再算会让剩余曲目匹配/编号
// 与整张专辑不一致，并可通过结果差异侧信道推断未授权曲目的信息。
func (s *TracksService) AlbumTagPreviewACL(albumID string, allow func(model.Track) bool) (AlbumTagPreview, bool) {
	all := s.AlbumTracksForMetaEdit(albumID)
	if len(all) == 0 {
		return AlbumTagPreview{}, false
	}
	matchTracks := all
	if allow != nil {
		matchTracks = make([]model.Track, 0, len(all))
		for _, t := range all {
			if allow(t) {
				matchTracks = append(matchTracks, t)
			}
		}
		if len(matchTracks) == 0 {
			return AlbumTagPreview{}, false
		}
	}
	metas := albummeta.LoadAlbumMeta()
	meta := model.Album{}
	if m, ok := metas[albumID]; ok {
		meta = m
	}
	// 专辑名/歌手与槽位均按完整专辑计算，与 AlbumTagPreview 完全一致。
	name := meta.Name
	if name == "" {
		name = all[0].AlbumName
	}
	artist := meta.Artist
	if artist == "" {
		artist = all[0].AlbumArtist
	}
	slots, kind := albummeta.TrackSlotMap(all, meta)
	views := make([]AlbumTagPreviewTrack, 0, len(matchTracks))
	for _, t := range matchTracks {
		item := AlbumTagPreviewTrack{
			ID:      t.ID,
			Name:    t.Name,
			Title:   t.Title,
			Artist:  t.Artist,
			TrackNo: t.TrackNo,
		}
		if s, ok := slots[t.ID]; ok {
			no := float64(s.No)
			title := s.Title
			match := s.How
			item.SuggestNo = &no
			item.SuggestTitle = &title
			item.Match = &match
		}
		views = append(views, item)
	}
	return AlbumTagPreview{
		OK: true, AlbumID: albumID, Matched: kind != "no_songs", Kind: kind,
		Album: AlbumTagPreviewAlbum{Name: name, Artist: artist,
			Year: float64(meta.Year), Source: meta.Source,
			ID: meta.PlatformID},
		Tracks: views,
	}, true
}
