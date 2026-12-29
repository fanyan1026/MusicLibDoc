package organize

import (
	"strings"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

// configFromMap 仅供测试对照旧的 map 配置口径；生产代码统一使用 ConfigFromSnapshot。
func configFromMap(cfg map[string]any) Config {
	org, _ := cfg["organize"].(map[string]any)
	c := Config{
		Inbox:           strings.TrimSpace(core.Str(org["inbox"])),
		Root:            strings.TrimSpace(core.Str(org["root"])),
		Template:        strings.TrimSpace(core.Str(org["template"])),
		Overwrite:       strings.ToLower(strings.TrimSpace(core.Str(org["overwrite"]))),
		ReuseAlbumDir:   true,
		DeleteSource:    core.Truthy(org["delete_source"]),
		AutoIngest:      core.Truthy(org["auto_ingest"]),
		VerifyIntegrity: true,
		FFmpegPath:      strings.TrimSpace(core.Str(org["ffmpeg_path"])),
		FFprobePath:     strings.TrimSpace(core.Str(org["ffprobe_path"])),
		LedgerBatch:     int(core.NumOr(org["ledger_batch"], 0)),
		Regions:         regionsFromConfig(cfg),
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
		c.VerifyIntegrity = v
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

// regionsFromConfig 解析配置中的 organize.regions 与分类规则；测试用旧口径参照。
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
