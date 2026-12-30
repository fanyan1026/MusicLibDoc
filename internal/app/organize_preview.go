package app

// 待整理预览缓存：预览扫描会遍历待整理目录并逐首读取标签，
// 在短 TTL 内复用同一身份与配置的收集结果，配置/曲库/地区变化由缓存 key 隔离。

import (
	"sync"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/organize"
)

const organizePreviewTTL = 5 * time.Second

type organizePreviewCacheState struct {
	mu  sync.Mutex
	key string
	at  time.Time
	res *organize.CollectResult
}

// CollectOrganizePreview 按缓存 key 返回待整理收集结果；未命中时执行 Collect 并写入缓存。
func (s *Service) CollectOrganizePreview(orgCfg organize.Config, cacheKey string) (*organize.CollectResult, error) {
	s.organizePreview.mu.Lock()
	cached := s.organizePreview.res
	hit := cached != nil && s.organizePreview.key == cacheKey &&
		time.Since(s.organizePreview.at) < organizePreviewTTL
	s.organizePreview.mu.Unlock()
	if hit {
		return cached, nil
	}
	res, err := organize.Collect(orgCfg, organize.DefaultLimit)
	if err != nil {
		return nil, err
	}
	s.organizePreview.mu.Lock()
	s.organizePreview.key = cacheKey
	s.organizePreview.at = time.Now()
	s.organizePreview.res = res
	s.organizePreview.mu.Unlock()
	return res, nil
}

// InvalidateOrganizePreview 清空待整理预览缓存。
func (s *Service) InvalidateOrganizePreview() {
	s.organizePreview.mu.Lock()
	s.organizePreview.key = ""
	s.organizePreview.res = nil
	s.organizePreview.mu.Unlock()
}
