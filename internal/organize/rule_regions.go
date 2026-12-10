package organize

// 分类与地区规则补全：整理（Collect）新建艺人时靠这里决定落位目录，
// 保证「库里已有的分类目录」优先于标签推断与地区缓存。

import (
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

// EnrichRuleRegions 按配置补上 ArtistRegions：先信库里已有的目录，
// 再用「识别歌手地区」的缓存给新艺人补位，最后按库形状决定要不要细分层。
func EnrichRuleRegions(cfg core.Obj, r *Rule) {
	if r == nil || len(r.Categories) == 0 || !strings.Contains(r.Template, "{分类}") {
		return
	}
	r.ArtistRegions = scanArtistRegions(r.Root, r.Categories)
	org, _ := cfg["organize"].(core.Obj)
	if len(org) == 0 {
		return
	}
	if m, def, enabled := RegionMapFromConfig(core.Obj{"organize": org}); enabled {
		m, def = AlignRegionMap(r.Root, m, def)
		sp, mode := RegionSplitFromConfig(core.Obj{"organize": org})
		shape := DetectSplitShape(r.Root, r.Categories, libraryAlbumDirs())
		MergeCachedRegions(r.ArtistRegions, LoadRegionCache(), m, def, sp,
			func(cat string) bool { return SplitWanted(mode, sp, cat, shape) })
	}
}
