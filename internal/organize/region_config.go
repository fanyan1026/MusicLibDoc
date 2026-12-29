package organize

// 地区配置解析：把 store 的原始 map 配置一次性读成类型化 RegionConfig，
// 业务层只消费结构体，不再在各处重复拆 organize.regions 的嵌套 map。

import (
	"strings"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// RegionConfig 是地区分类层用到的配置快照。
type RegionConfig struct {
	Enabled    bool
	Skip       []string
	Dirs       map[string]string
	CountryMap map[string]string
	Default    string
	Manual     map[string]string
	Split      RegionSplit
	SplitMode  string
	Categories []CategoryRule

	// hasOrganize 保留旧 EnrichRuleRegions 的语义：organize 段为空时
	// 只做规则换名与库内目录反推，不再补缓存和手工归类。
	hasOrganize bool
}

// Config 是整理域的类型化配置快照：organize 段里的默认值、裁剪和范围钳制
// 已由 store.ConfigFromObj 统一落地，这里只做字段投影与地区目录归一化。
type Config struct {
	Inbox           string
	Root            string
	Template        string
	Overwrite       string
	ReuseAlbumDir   bool
	DeleteSource    bool
	AutoIngest      bool
	AutoIngestDelay time.Duration
	VerifyIntegrity bool
	FFmpegPath      string
	FFprobePath     string
	LedgerBatch     int
	Regions         RegionConfig
	// Allowed 可选：只收集通过过滤的待整理文件（如网关逐用户 ACL）。
	// 过滤发生在 CUE 整轨剔除与 limit 截断之前，保证 Total/Truncated/
	// Warnings 与可见条目使用同一口径；为空表示不限制。
	Allowed func(string) bool
}

// ConfigFromSnapshot 从 store 的类型化配置快照投影整理域配置：默认值和范围
// 钳制只在 store 解析时落一次，这里不再重复判断。
func ConfigFromSnapshot(cfg *store.Config) Config {
	if cfg == nil {
		cfg = store.ConfigFromObj(nil)
	}
	org := cfg.Organize
	c := Config{
		Inbox:           org.Inbox,
		Root:            org.Root,
		Template:        org.Template,
		Overwrite:       org.Overwrite,
		ReuseAlbumDir:   org.ReuseAlbumDir,
		DeleteSource:    org.DeleteSource,
		AutoIngest:      org.AutoIngest,
		AutoIngestDelay: time.Duration(org.AutoIngestDelay) * time.Second,
		VerifyIntegrity: org.VerifyIntegrity,
		FFmpegPath:      org.FFmpegPath,
		FFprobePath:     org.FFprobePath,
		LedgerBatch:     org.LedgerBatch,
	}
	c.Regions = regionsFromSnapshot(org)
	return c
}

func regionsFromSnapshot(org store.OrganizeConfig) RegionConfig {
	r := org.Regions
	rc := RegionConfig{
		Enabled:     r.Enabled,
		hasOrganize: org.Configured,
		Skip:        r.Skip,
	}
	rc.Dirs = cleanSnapshotDirs(r.Dirs)
	rc.Manual = snapshotManualRegions(r.Manual, rc.Dirs)
	rc.CountryMap, rc.Default = snapshotRegionMap(r.Map, r.Default)
	rc.Split, rc.SplitMode = snapshotRegionSplit(r.Split)
	if rc.Enabled {
		rules := make([]CategoryRule, 0, len(org.Categories))
		for _, c := range org.Categories {
			rules = append(rules, CategoryRule{Dir: c.Dir, Keywords: c.Keywords, CJK: c.CJK, Script: c.Script})
		}
		rules = appendBuiltinCategoryRules(rules)
		RenameCategoryDirs(rules, rc.Dirs)
		otherDir := strings.TrimSpace(rc.Dirs["其它"])
		if otherDir == "" {
			otherDir = "其它"
		}
		for i := range rules {
			if strings.TrimSpace(rules[i].Dir) == otherDir {
				rules[i].Other = true
				break
			}
		}
		rc.Categories = rules
	}
	return rc
}

func cleanSnapshotDirs(src map[string]string) map[string]string {
	if len(src) == 0 {
		return nil
	}
	out := make(map[string]string, len(src))
	for k, v := range src {
		std := strings.TrimSpace(k)
		dir := strings.TrimSpace(v)
		if std != "" && dir != "" {
			out[std] = dir
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func snapshotManualRegions(raw map[string]string, dirs map[string]string) map[string]string {
	out := map[string]string{}
	dirToCat := map[string]string{}
	for c, d := range dirs {
		if d = strings.TrimSpace(d); d != "" {
			dirToCat[d] = c
		}
	}
	for k, v := range raw {
		key := normArtistKey(k)
		cat := cleanRegionCategory(v)
		if key == "" || cat == "" {
			continue
		}
		if _, isCat := dirs[cat]; !isCat {
			if c, ok := dirToCat[cat]; ok {
				cat = c
			}
		}
		out[key] = cat
	}
	return out
}

func snapshotRegionMap(raw map[string]string, defRaw string) (map[string]string, string) {
	out := map[string]string{}
	for k, v := range raw {
		code := strings.ToUpper(strings.TrimSpace(k))
		dir := cleanRegionCategory(v)
		if code != "" && dir != "" {
			out[code] = dir
		}
	}
	def := cleanRegionCategory(defRaw)
	if def == "" {
		if strings.TrimSpace(defRaw) != "" && isArtistPlaceholder(defRaw) {
			def = "其它"
		}
	}
	return out, def
}

func snapshotRegionSplit(sp store.RegionSplitConfig) (RegionSplit, string) {
	mode := sp.Mode
	if mode != SplitOn && mode != SplitOff {
		mode = SplitAuto
	}
	return RegionSplit{Male: sp.Male, Female: sp.Female, Group: sp.Group}, mode
}

// ImplicitOtherFallback 没配兜底类时，把「其它」这一类当兜底。
// 只要分类规则或地区类别表里有「其它」，空国家码、没映射的码都落到它的目录名上。
func (rc RegionConfig) ImplicitOtherFallback() string {
	if d := strings.TrimSpace(rc.Dirs["其它"]); d != "" {
		return d
	}
	for _, r := range rc.Categories {
		if strings.TrimSpace(r.Dir) == "其它" {
			return "其它"
		}
	}
	return ""
}

func cloneStringMap(in map[string]string) map[string]string {
	if in == nil {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}
