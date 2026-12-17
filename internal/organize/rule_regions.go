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
		// 没显式配兜底时，用「其它」这一类兜底：识别不出地区的直接进其它。
		if strings.TrimSpace(def) == "" {
			def = ImplicitOtherFallback(cfg)
		}
		// 用户固定了「华语→国语」这类目录名时，先换名再对齐：
		// 显式指定的名字就是最终名字，库里有同名目录会直接复用，没有就按它新建。
		m, def = RenameRegionMap(m, def, CategoryDirsFromConfig(cfg))
		m, def = AlignRegionMap(r.Root, m, def)
		sp, mode := RegionSplitFromConfig(core.Obj{"organize": org})
		shape := DetectSplitShape(r.Root, r.Categories, libraryAlbumDirs())
		// 缓存只读一次：LoadRegionCache 要持全局锁、读盘并复制整份内置清单，
		// 手工归类循环里逐条调用会变成 N 次磁盘读 + N 次大 map 复制。
		cache := LoadRegionCache()
		MergeCachedRegions(r.ArtistRegions, cache, m, def, sp,
			func(cat string) bool { return SplitWanted(mode, sp, cat, shape) })

		// 手工归类最后盖一层：用户在「地区分配表」里纠正过的艺人，
		// 不再受识别结果影响；类别名同样先换成库里的目录名。
		if manual := ManualRegionsFromConfig(cfg); len(manual) > 0 {
			dirs := CategoryDirsFromConfig(cfg)
			for key, cat := range manual {
				if dir, ok := dirs[cat]; ok {
					cat = dir
				}
				if SplitWanted(mode, sp, cat, shape) {
					// 手工只定类别，细分档按缓存里的性别/组合推。
					entry := cache[key]
					cat = JoinCategory(cat, SubDirForEntry(entry, sp))
				}
				r.ArtistRegions[key] = cat
			}
		}
	}
}
