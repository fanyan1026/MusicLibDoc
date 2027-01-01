package app

// 待整理预览缓存：预览扫描会遍历待整理目录并逐首读取标签，
// 在短 TTL 内复用同一身份与配置的收集结果，配置/曲库/地区变化由缓存 key 隔离。

import (
	"github.com/fanyan1026/MusicLibDoc/internal/readmodel"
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

// OrganizePreviewResponse 是待整理预览的有序响应协议。
type OrganizePreviewResponse struct {
	DryRun    bool                       `json:"dry_run"`
	Inbox     string                     `json:"inbox"`
	Root      string                     `json:"root"`
	Template  string                     `json:"template"`
	Overwrite string                     `json:"overwrite"`
	Items     []OrganizePreviewItem      `json:"items"`
	Summary   OrganizePreviewSummaryView `json:"summary"`
	Warnings  []string                   `json:"warnings"`
}

// BuildPreview 把收集结果投影为响应，并按访客口径脱敏路径与备注。
func (s *OrganizeService) BuildPreview(res *organize.CollectResult, viewer bool) OrganizePreviewResponse {
	return buildOrganizePreview(res, viewer)
}

func buildOrganizePreview(res *organize.CollectResult, viewer bool) OrganizePreviewResponse {
	items := organizePreviewItems(res.Items, nil)
	items = maskOrganizePreviewItems(viewer, items)
	warnings := maskOrganizePreviewWarnings(viewer, res, res.Warnings)
	return OrganizePreviewResponse{
		DryRun: true, Inbox: readmodel.ViewerPath(viewer, res.Inbox), Root: readmodel.ViewerPath(viewer, res.Root),
		Template: res.Template, Overwrite: res.Overwrite, Items: items,
		Summary: organizePreviewSummary(res), Warnings: warnings,
	}
}

// MaskOrganizePreviewWarnings 按访客口径脱敏预览警告，路径来源覆盖待整理/目标根与条目。
func (s *OrganizeService) MaskPreviewWarnings(viewer bool, res *organize.CollectResult, warnings []string) []string {
	return maskOrganizePreviewWarnings(viewer, res, warnings)
}

func maskOrganizePreviewWarnings(viewer bool, res *organize.CollectResult, warnings []string) []string {
	if warnings == nil {
		warnings = []string{}
	}
	if !viewer {
		return warnings
	}
	hints := []string{res.Inbox, res.Root}
	for _, it := range res.Items {
		hints = append(hints, it.Src, it.Dst, it.DstDir)
	}
	masked := make([]string, len(warnings))
	for i, warning := range warnings {
		masked[i] = readmodel.MaskViewerNoteText(true, warning, hints...)
	}
	return masked
}

// MaskOrganizePreviewItems 返回只读访客脱敏后的副本：绝对路径换成文件名/目录名，
// 备注与受阻原因里的绝对路径一并脱敏；规划结果本身照常可见。
func (s *OrganizeService) MaskPreviewItems(viewer bool, items []OrganizePreviewItem) []OrganizePreviewItem {
	return maskOrganizePreviewItems(viewer, items)
}

func maskOrganizePreviewItems(viewer bool, items []OrganizePreviewItem) []OrganizePreviewItem {
	if !viewer {
		return items
	}
	out := make([]OrganizePreviewItem, len(items))
	copy(out, items)
	for i := range out {
		orig := items[i]
		hints := []string{orig.Src, orig.Dst, orig.Dir}
		out[i].Src = readmodel.ViewerPath(true, orig.Src)
		out[i].Dst = readmodel.ViewerPath(true, orig.Dst)
		out[i].Dir = readmodel.ViewerPath(true, orig.Dir)
		out[i].Reason = readmodel.MaskViewerNoteText(true, orig.Reason, hints...)
		out[i].DirHint = readmodel.MaskViewerNoteText(true, orig.DirHint, hints...)
		out[i].Reused = readmodel.MaskViewerNoteText(true, orig.Reused, hints...)
		out[i].ReadError = readmodel.MaskViewerNoteText(true, orig.ReadError, hints...)
		if len(orig.Notes) > 0 {
			out[i].Notes = make([]string, len(orig.Notes))
			for j, note := range orig.Notes {
				out[i].Notes[j] = readmodel.MaskViewerNoteText(true, note, hints...)
			}
		}
	}
	return out
}

// CollectOrganizePreview 按缓存 key 返回待整理收集结果；未命中时执行 Collect 并写入缓存。
func (s *OrganizeService) CollectOrganizePreview(orgCfg organize.Config, cacheKey string) (*organize.CollectResult, error) {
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
func (s *OrganizeService) InvalidateOrganizePreview() {
	s.organizePreview.mu.Lock()
	s.organizePreview.key = ""
	s.organizePreview.res = nil
	s.organizePreview.mu.Unlock()
}
