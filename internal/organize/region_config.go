package organize

// 地区配置解析：把 store 的原始 map 配置一次性读成类型化 RegionConfig，
// 业务层只消费结构体，不再在各处重复拆 organize.regions 的嵌套 map。

import (
	"strings"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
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

// Config 是整理域的类型化配置快照：当前配置页 organize 段里规划与地区识别
// 需要的字段已一次解析完成，业务函数不再接收整份配置 map。
type Config struct {
	Inbox           string
	Root            string
	Template        string
	Overwrite       string
	ReuseAlbumDir   bool
	DeleteSource    bool
	AutoIngest      bool
	AutoIngestDelay time.Duration
	VerifyIntegrity *bool
	FFmpegPath      string
	FFprobePath     string
	LedgerBatch     int
	Regions         RegionConfig
	// Allowed 可选：只收集通过过滤的待整理文件（如网关逐用户 ACL）。
	// 过滤发生在 CUE 整轨剔除与 limit 截断之前，保证 Total/Truncated/
	// Warnings 与可见条目使用同一口径；为空表示不限制。
	Allowed func(string) bool
}

// configFromMap 仅供测试对照旧的 map 配置口径；生产代码统一使用 ConfigFromSnapshot。
func configFromMap(cfg map[string]any) Config {
	org, _ := cfg["organize"].(map[string]any)
	c := Config{
		Inbox:         strings.TrimSpace(core.Str(org["inbox"])),
		Root:          strings.TrimSpace(core.Str(org["root"])),
		Template:      strings.TrimSpace(core.Str(org["template"])),
		Overwrite:     strings.ToLower(strings.TrimSpace(core.Str(org["overwrite"]))),
		ReuseAlbumDir: true,
		DeleteSource:  core.Truthy(org["delete_source"]),
		AutoIngest:    core.Truthy(org["auto_ingest"]),
		FFmpegPath:    strings.TrimSpace(core.Str(org["ffmpeg_path"])),
		FFprobePath:   strings.TrimSpace(core.Str(org["ffprobe_path"])),
		LedgerBatch:   int(core.NumOr(org["ledger_batch"], 0)),
		Regions:       regionsFromConfig(cfg),
	}
	delaySec := int(core.NumOr(org["auto_ingest_delay"], 120))
	if delaySec < 30 {
		delaySec = 30
	}
	if delaySec > 3600 {
		delaySec = 3600
	}
	c.AutoIngestDelay = time.Duration(delaySec) * time.Second
	if v, ok := org["verify_integrity"].(bool); ok {
		c.VerifyIntegrity = &v
	}
	if c.Overwrite == "" {
		c.Overwrite = "quality"
	}
	if c.Template == "" {
		c.Template = DefaultTemplate
	}
	if b, ok := org["reuse_album_dir"].(bool); ok {
		c.ReuseAlbumDir = b
	}
	return c
}

// ConfigFromSnapshot 从 store 的类型化配置快照构造整理域配置：默认值与
// 范围钳制仍只在整理域决定，不要求调用方为了整理判断再克隆整份配置 map。
func ConfigFromSnapshot(cfg *store.Config) Config {
	if cfg == nil {
		return configFromMap(map[string]any{})
	}
	org := cfg.Organize
	c := Config{
		Inbox:         strings.TrimSpace(org.Inbox),
		Root:          strings.TrimSpace(org.Root),
		Template:      strings.TrimSpace(org.Template),
		Overwrite:     strings.ToLower(strings.TrimSpace(org.Overwrite)),
		ReuseAlbumDir: true,
		DeleteSource:  org.DeleteSource,
		AutoIngest:    org.AutoIngest,
		FFmpegPath:    strings.TrimSpace(org.FFmpegPath),
		FFprobePath:   strings.TrimSpace(org.FFprobePath),
		LedgerBatch:   org.LedgerBatch,
	}
	delaySec := 120
	if org.AutoIngestDelaySet {
		delaySec = org.AutoIngestDelay
	}
	if delaySec < 30 {
		delaySec = 30
	}
	if delaySec > 3600 {
		delaySec = 3600
	}
	c.AutoIngestDelay = time.Duration(delaySec) * time.Second
	if org.VerifyIntegritySet {
		v := org.VerifyIntegrity
		c.VerifyIntegrity = &v
	}
	if c.Overwrite == "" {
		c.Overwrite = "quality"
	}
	if c.Template == "" {
		c.Template = DefaultTemplate
	}
	if org.ReuseAlbumDirSet {
		c.ReuseAlbumDir = org.ReuseAlbumDir
	}
	c.Regions = regionsFromSnapshot(org)
	return c
}

func regionsFromSnapshot(org store.OrganizeConfig) RegionConfig {
	r := org.Regions
	rc := RegionConfig{
		Enabled:     true,
		hasOrganize: org.OrganizeSet,
	}
	if r.EnabledSet {
		rc.Enabled = r.Enabled
	}
	if r.RegionsSet {
		rc.Skip = make([]string, 0, len(r.Skip))
		for _, s := range r.Skip {
			if s = strings.TrimSpace(s); s != "" {
				rc.Skip = append(rc.Skip, s)
			}
		}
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
	mode := SplitAuto
	if sp.ModeSet {
		switch strings.ToLower(strings.TrimSpace(sp.Mode)) {
		case SplitOn:
			mode = SplitOn
		case SplitOff:
			mode = SplitOff
		}
	} else if sp.EnabledSet {
		if !sp.Enabled {
			mode = SplitOff
		} else if sp.MaleSet {
			mode = SplitOn
		}
	}
	name := func(v, def string) string {
		if v = strings.TrimSpace(v); v != "" {
			return v
		}
		return def
	}
	out := RegionSplit{
		Male:   name(sp.Male, "男歌手"),
		Female: name(sp.Female, "女歌手"),
		Group:  name(sp.Group, "组合"),
	}
	if out.Male == "" && out.Female == "" && out.Group == "" {
		mode = SplitOff
	}
	return out, mode
}

// regionsFromConfig 解析配置中的 organize.regions 与分类规则；外部包通过
// ConfigFrom 获取 RegionConfig，测试可直接调用验证解析细节。
func regionsFromConfig(cfg map[string]any) RegionConfig {
	org, _ := cfg["organize"].(map[string]any)
	reg, _ := org["regions"].(map[string]any)

	rc := RegionConfig{
		Enabled:     true,
		hasOrganize: len(org) > 0,
	}
	if b, ok := reg["enabled"].(bool); ok {
		rc.Enabled = b
	}
	rc.Skip = parseRegionSkip(reg)
	rc.Dirs = parseRegionDirs(reg)
	rc.Manual = parseManualRegions(reg, rc.Dirs)
	rc.CountryMap, rc.Default = parseRegionMap(reg)
	rc.Split, rc.SplitMode = parseRegionSplit(reg)
	rc.Categories = parseCategoryRules(org, rc.Dirs, rc.Enabled)
	return rc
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

func parseRegionSkip(reg map[string]any) []string {
	if reg == nil {
		return nil
	}
	list := core.ParseStringList(reg["skip"])
	out := make([]string, 0, len(list))
	for _, s := range list {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func parseRegionDirs(reg map[string]any) map[string]string {
	src, _ := reg["dirs"].(map[string]any)
	if len(src) == 0 {
		return nil
	}
	out := map[string]string{}
	for k, v := range src {
		std := strings.TrimSpace(k)
		dir := strings.TrimSpace(core.Str(v))
		if std != "" && dir != "" {
			out[std] = dir
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func parseManualRegions(reg map[string]any, dirs map[string]string) map[string]string {
	out := map[string]string{}
	raw, ok := reg["manual"].(map[string]any)
	if !ok {
		return out
	}
	// 早期界面把「库里文件夹名」（如 2）写进了手工归类；这里转回类别名，
	// 否则预览时按类别找不到规则，会落到意料之外的目录。
	dirToCat := map[string]string{}
	for c, d := range dirs {
		if d = strings.TrimSpace(d); d != "" {
			dirToCat[d] = c
		}
	}
	for k, v := range raw {
		key := normArtistKey(k)
		cat := cleanRegionCategory(core.Str(v))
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

func parseRegionMap(reg map[string]any) (map[string]string, string) {
	out := map[string]string{}
	if m, ok := reg["map"].(map[string]any); ok {
		for k, v := range m {
			code := strings.ToUpper(strings.TrimSpace(k))
			dir := cleanRegionCategory(core.Str(v))
			if code != "" && dir != "" {
				out[code] = dir
			}
		}
	}
	def := cleanRegionCategory(core.Str(reg["default"]))
	if def == "" {
		// 群星/合辑/Various Artists 是专辑占位艺人名，不是地区分类；
		// 旧配置里若把它写成兜底类别，回退到「其它」。
		if rawDef := strings.TrimSpace(core.Str(reg["default"])); rawDef != "" && isArtistPlaceholder(rawDef) {
			def = "其它"
		}
	}
	return out, def
}

// parseRegionSplit 读细分配置，缺省用「男歌手 / 女歌手 / 组合」。
// 默认 auto：跟着库里现有结构走；mode=on/off 才是显式选择。
func parseRegionSplit(reg map[string]any) (RegionSplit, string) {
	split, _ := reg["split"].(map[string]any)
	mode := SplitAuto
	if m, ok := split["mode"].(string); ok {
		switch strings.ToLower(strings.TrimSpace(m)) {
		case SplitOn:
			mode = SplitOn
		case SplitOff:
			mode = SplitOff
		}
	} else if b, ok := split["enabled"].(bool); ok {
		// 老配置只有 enabled：真用细分过的库才保留「强制开」，
		// 默认值 true 不代表用户想细分，按 auto 处理更稳。
		if !b {
			mode = SplitOff
		} else if _, explicit := split["male"]; explicit {
			mode = SplitOn
		}
	}
	name := func(k, def string) string {
		if v := strings.TrimSpace(core.Str(split[k])); v != "" {
			return v
		}
		return def
	}
	sp := RegionSplit{
		Male:   name("male", "男歌手"),
		Female: name("female", "女歌手"),
		Group:  name("group", "组合"),
	}
	if sp.Male == "" && sp.Female == "" && sp.Group == "" {
		mode = SplitOff
	}
	return sp, mode
}

// parseCategoryRules 从整份配置里取分类规则。
// 和整理时一样先把标准分类名换成用户固定的库内目录名，避免后台统计
// 按「华语」去库里找、而库里的那一层其实叫「国语」。
func parseCategoryRules(org map[string]any, dirs map[string]string, enabled bool) []CategoryRule {
	if !enabled {
		return nil
	}
	rules := ParseCategoryRules(org["categories"])
	// 华语 / 日韩 / 欧美 内置兜底规则：老配置没写这三类时也能按名字形判个大概，
	// 免得没识别到国家码的新艺人只能落「其它」。用户自己写的规则永远排在前面。
	rules = appendBuiltinCategoryRules(rules)
	RenameCategoryDirs(rules, dirs)
	// 「其它」那一类打上兜底标记：改名成库里的「其他」之后仍然认得出来。
	otherDir := strings.TrimSpace(dirs["其它"])
	if otherDir == "" {
		otherDir = "其它"
	}
	for i := range rules {
		if strings.TrimSpace(rules[i].Dir) == otherDir {
			rules[i].Other = true
			break
		}
	}
	return rules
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
