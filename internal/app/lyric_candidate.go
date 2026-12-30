package app

// 歌词候选定位用例：前端选中候选后，优先使用随请求带回的歌词正文；
// 没有正文时按平台来源与候选 ID/标题重新检索，避免重复请求平台。

import (
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/provider"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// PickLyricCandidate 从候选弹窗提交的数据定位目标歌词候选。
func (s *LyricsService) PickLyricCandidate(rec model.Track, cfg *store.Config, choice map[string]any) (*core.Candidate, bool) {
	src := core.Str(choice["source"])
	cid := core.Str(choice["id"])
	if text := core.Str(choice["text"]); text != "" {
		return &core.Candidate{Source: src, ID: cid, Text: text}, true
	}
	cands := provider.SearchAll(rec, provider.NewRuntime(cfg), 5)
	for i := range cands {
		if cands[i].Source == src && cands[i].ID == cid {
			return &cands[i], true
		}
	}
	if title := core.Str(choice["title"]); title != "" {
		for i := range cands {
			if cands[i].Source == src && cands[i].Title == title {
				return &cands[i], true
			}
		}
	}
	return nil, false
}
