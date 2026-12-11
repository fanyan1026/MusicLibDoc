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
	// 总开关关掉：分类层整体不参与，{分类}/ 这一层按「取不到分类」处理，
	// 库里已分好的目录不动，只是新歌不再往分类目录里落。
	if !RegionLayerEnabled(cfg) {
		r.Categories = nil
		return
	}
	// 先把规则里的标准分类名换成用户固定的目录名，再拿它去扫库里已有目录：
	// 否则「华语」规则永远匹配不到叫「国语」的那一层，库里的目录会被当成不存在。
	RenameCategoryDirs(r.Categories, CategoryDirsFromConfig(cfg))
	r.ArtistRegions = scanArtistRegions(r.Root, r.Categories)
	org, _ := cfg["organize"].(core.Obj)
	if len(org) == 0 {
		return
	}
	if m, def, enabled := RegionMapFromConfig(core.Obj{"organize": org}); enabled {
		// 用户固定了「华语→国语」这类目录名时，先换名再对齐：
		// 显式指定的名字就是最终名字，库里有同名目录会直接复用，没有就按它新建。
		m, def = RenameRegionMap(m, def, CategoryDirsFromConfig(cfg))
		m, def = AlignRegionMap(r.Root, m, def)
		sp, mode := RegionSplitFromConfig(core.Obj{"organize": org})
		shape := DetectSplitShape(r.Root, r.Categories, libraryAlbumDirs())
		MergeCachedRegions(r.ArtistRegions, LoadRegionCache(), m, def, sp,
			func(cat string) bool { return SplitWanted(mode, sp, cat, shape) })
	}
}
