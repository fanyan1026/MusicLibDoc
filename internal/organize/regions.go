package organize

// 歌手地区缓存与「国家码 → 分类目录」映射。
//
// 分工：
//   - 库里已有目录（scanArtistRegions）最可信，优先用；
//   - 库里没有的新艺人，用这里缓存的国家码映射到分类目录；
//   - 缓存由「识别歌手地区」任务填充，任务只在用户点按钮时跑，不自动联网。
//
// 缓存是普通的 JSON 文件（data/artist_region.json），可以手工改、可以删。
// 识别错了的直接改掉即可，不会影响已经在库里的目录。

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// ArtistRegionFile 是缓存文件名，和曲库、账本同目录。
const ArtistRegionFile = "artist_region.json"

// RegionSourceOnlineMiss 表示「联网重查过但没查到国家码，保留内置兜底」。
// 和 local 区分开：它已经联网核对过，不会在下一轮强制重查里被反复挑中。
const RegionSourceOnlineMiss = "musicbrainz-miss"

// RegionEntry 是一个艺人的地区识别结果。
type RegionEntry struct {
	Name   string `json:"name,omitempty"`   // 展示用的原始艺人名；键是归一化后的，不能直接给用户看
	Code   string `json:"code"`             // ISO 3166-1 国家码，可能为空（查不到）
	Area   string `json:"area"`             // 地区名，如 United Kingdom
	Gender string `json:"gender,omitempty"` // MusicBrainz 的 gender：male / female / 其他
	Type   string `json:"type,omitempty"`   // MusicBrainz 的 type：Person / Group …
	At     int64  `json:"at"`               // 识别时间
	Source string `json:"source"`           // musicbrainz（目前唯一来源）
}

// RegionCachePath 返回缓存文件绝对路径。
func RegionCachePath() string { return filepath.Join(store.DataDir(), ArtistRegionFile) }

// regionMu 保护地区缓存的「读—改—写」。识别任务与「忘记某位艺人」会并发
// 改同一份文件；没有互斥时后者删掉的条目会被前者用启动时的旧快照写回去。
// regionCacheGen 在每次成功落盘后递增，供依赖地区缓存的派生缓存（例如歌曲
// 分类统计）做失效判断，避免缓存键只看配置/曲库版本而一直返回旧分类。
var (
	regionMu       sync.Mutex
	regionCacheGen atomic.Uint64
)

// RegionCacheVersion 返回地区缓存版本。成功写入磁盘缓存后递增。
func RegionCacheVersion() uint64 {
	return regionCacheGen.Load()
}

// LoadRegionCache 读缓存。文件不存在或损坏都返回空表，不阻断整理。
func LoadRegionCache() map[string]RegionEntry {
	regionMu.Lock()
	defer regionMu.Unlock()
	return loadRegionCacheLocked()
}

func loadRegionCacheLocked() map[string]RegionEntry {
	// 先铺内置本地清单：常见歌手不用联网就能定类，识别任务也会跳过他们。
	out := SeedArtists()
	// 用户点过「忘记」的清单条目不再回来（配置 regions.skip 里记着归一后的名字）。
	for _, k := range RegionsSkip(store.LoadConfig()) {
		delete(out, normArtistKey(k))
	}
	// 联网结果覆盖本地清单：查到的更准，用户「忘记」后重查的也以磁盘为准。
	for k, v := range loadRegionDisk() {
		out[normArtistKey(k)] = v
	}
	return out
}

// loadRegionDisk 只读磁盘缓存文件，不含内置清单。写回时要用这个，
// 否则每次保存都会把几百条清单条目固化进用户文件，之后清单更新也覆盖不掉。
func loadRegionDisk() map[string]RegionEntry {
	out := map[string]RegionEntry{}
	b, err := os.ReadFile(RegionCachePath())
	if err != nil {
		return out
	}
	var raw map[string]RegionEntry
	if err := json.Unmarshal(b, &raw); err != nil {
		return out
	}
	for k, v := range raw {
		out[normArtistKey(k)] = v
	}
	return out
}

// RegionsSkip 读配置里的 regions.skip（用户点过「忘记」的清单艺人）。
func RegionsSkip(cfg core.Obj) []string {
	org, _ := cfg["organize"].(core.Obj)
	reg, _ := org["regions"].(core.Obj)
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

// MergeRegionCache 只把本次真正查到的条目合并进磁盘上的最新缓存，不会用
// 任务启动时的整份快照覆盖别人（例如用户刚点的「忘记」）的改动。
func MergeRegionCache(delta map[string]RegionEntry) (int, error) {
	regionMu.Lock()
	defer regionMu.Unlock()
	cur := loadRegionDisk()
	for k, v := range delta {
		cur[normArtistKey(k)] = v
	}
	if err := saveRegionCacheLocked(cur); err != nil {
		return 0, err
	}
	return len(cur), nil
}

// UpdateRegionCache 在锁内做一次 load-modify-save，供「忘记某位艺人」使用。
func UpdateRegionCache(fn func(map[string]RegionEntry)) (int, error) {
	regionMu.Lock()
	defer regionMu.Unlock()
	cur := loadRegionDisk()
	fn(cur)
	if err := saveRegionCacheLocked(cur); err != nil {
		return 0, err
	}
	return len(cur), nil
}

func saveRegionCacheLocked(m map[string]RegionEntry) error {
	b, err := json.MarshalIndent(m, "", " ")
	if err != nil {
		return err
	}
	path := RegionCachePath()
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil { // #nosec G301 -- 缓存目录与音乐库同级，需要同组可读
		return err
	}
	// 临时文件名必须唯一：固定 ".tmp" 时两个写者会互相踩，写出半个/交错 JSON，
	// 加载失败又会被当成空表，表现为地区分类整体失效。
	f, err := os.CreateTemp(dir, ArtistRegionFile+".*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	if _, err := f.Write(b); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Chmod(tmp, 0o644); err != nil { // #nosec G302 -- 地区缓存文件由多个进程/用户读取
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	regionCacheGen.Add(1)
	return nil
}

// RegionLayerEnabled 返回「地区 / 语种分类层」的总开关。默认开，
// 只有明确写成 regions.enabled=false 才关。
func RegionLayerEnabled(cfg core.Obj) bool {
	org, _ := cfg["organize"].(core.Obj)
	reg, _ := org["regions"].(core.Obj)
	if b, ok := reg["enabled"].(bool); ok {
		return b
	}
	return true
}

// CategoryDirsFromConfig 读「标准分类名 → 库里实际目录名」的固定映射。
//
// 有的库把华语那层叫「国语」「中文歌手」，靠 regionAliases 猜只能覆盖常见叫法；
// 用户在设置里固定下来以后，规则里的「华语」直接换成那个目录名，不再走猜测。
func CategoryDirsFromConfig(cfg core.Obj) map[string]string {
	org, _ := cfg["organize"].(core.Obj)
	reg, _ := org["regions"].(core.Obj)
	src, _ := reg["dirs"].(core.Obj)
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

// RenameCategoryDirs 把一条规则里的标准分类名换成用户固定的目录名。
func RenameCategoryDirs(cats []CategoryRule, dirs map[string]string) {
	if len(dirs) == 0 {
		return
	}
	for i := range cats {
		if d, ok := dirs[cats[i].Dir]; ok && d != "" {
			cats[i].Dir = d
		}
	}
}

// RenameRegionMap 同一套固定映射，作用在「国家码 → 分类目录」和兜底目录上。
func RenameRegionMap(m map[string]string, def string, dirs map[string]string) (map[string]string, string) {
	if len(dirs) == 0 {
		return m, def
	}
	for k, v := range m {
		if d, ok := dirs[v]; ok && d != "" {
			m[k] = d
		}
	}
	if d, ok := dirs[def]; ok && d != "" {
		def = d
	}
	return m, def
}

// RegionMapFromConfig 取配置里的「国家码 → 分类目录」映射与兜底目录。
//
// 默认值覆盖中文音乐库最常见的三档：大中华区 → 华语，日韩 → 日韩，
// 其他有国家码的一律 → 欧美（只在用户没删掉默认时才生效）。
func RegionMapFromConfig(cfg core.Obj) (map[string]string, string, bool) {
	org, _ := cfg["organize"].(core.Obj)
	reg, _ := org["regions"].(core.Obj)
	enabled := true
	if b, ok := reg["enabled"].(bool); ok {
		enabled = b
	}
	out := map[string]string{}
	if m, ok := reg["map"].(core.Obj); ok {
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
	return out, def, enabled
}

// isArtistPlaceholder 判断一个名字是不是「群星/合辑」这类占位艺人。
// 地区分类里不允许出现这些值，否则会被当成真实地区目录。
func isArtistPlaceholder(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "群星", "合辑", "精选集", "various artists", "various", "va", "multiple artists", "各种艺术家", "众艺人":
		return true
	}
	return false
}

// cleanRegionCategory 去掉分类值首尾空白；占位艺人名统一视为空。
func cleanRegionCategory(s string) string {
	s = strings.TrimSpace(s)
	if s == "" || isArtistPlaceholder(s) {
		return ""
	}
	return s
}

// ManualRegionsFromConfig 读「手工归类」：艺人生成到类别，优先级高于识别结果。
func ManualRegionsFromConfig(cfg core.Obj) map[string]string {
	out := map[string]string{}
	org, _ := cfg["organize"].(core.Obj)
	reg, _ := org["regions"].(core.Obj)
	if raw, ok := reg["manual"].(core.Obj); ok {
		dirs := CategoryDirsFromConfig(cfg)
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
	}
	return out
}

// ImplicitOtherFallback 没配兜底类时，把「其它」这一类当兜底。
//
// 用户的预期是「识别不出地区的直接进其它」。只要分类规则或地区类别表里
// 有「其它」这一类，就让空国家码、没映射的码都落到它的目录名上。
func ImplicitOtherFallback(cfg core.Obj) string {
	dirs := CategoryDirsFromConfig(cfg)
	if d := strings.TrimSpace(dirs["其它"]); d != "" {
		return d
	}
	for _, r := range CategoryRulesFromConfig(cfg) {
		if strings.TrimSpace(r.Dir) == "其它" {
			return "其它"
		}
	}
	return ""
}

// CategoryForCountry 把国家码换成分类目录名。
//
// 没识别出国家码（空码）或码没映射时，都落到 def（「其它」这类兜底类）：
// 以前空码直接返回空串，导致识别不出来的艺人哪一层都不进，
// 用户还得手工再分一次。
func CategoryForCountry(code string, m map[string]string, def string) string {
	code = strings.ToUpper(strings.TrimSpace(code))
	if code == "" {
		return def
	}
	if dir, ok := m[code]; ok {
		return dir
	}
	// 内置口径：中东、拉美、俄罗斯、澳洲都算欧美。只在用户确实用了「欧美」
	// 这一类（映射里出现过）时才补，避免把用户删掉的类别又变出来；
	// 用户自己往别的类别里加同一个码，永远优先。
	if builtinCat, ok := builtinCodeGroups[code]; ok && usesCategory(m, builtinCat) {
		return builtinCat
	}
	return def
}
