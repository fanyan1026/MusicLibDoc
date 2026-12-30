// Package artistmeta 提供歌手解析、别名归一、专辑艺人投票与专辑分组元数据。
// 仅依赖领域模型与低层配置/清单包，供扫描流程与 app 读模型共用。
package artistmeta

import (
	"crypto/sha1" // #nosec G505 -- 仅用于稳定曲目/歌手 ID，不是安全哈希；换算法会改库内主键
	"encoding/hex"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"github.com/fanyan1026/MusicLibDoc/internal/artistkey"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/seed"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// feat/ft 前必须有词边界或分隔符，避免把 Taylor Swift 结尾的 "ft" 当成
// feat 缩写切掉（实测把歌手显示成 "Taylor Swi"）。\b 只覆盖 ASCII 边界，
// 中文歌手后直接跟 ft 的场景（周杰伦ft.）也允许。
var (
	featCutRe   = regexp.MustCompile(`(?i)(?:\s*[,，]?\s*\b(?:feat\.?|ft\.?|featuring|with)\b\s*)|(?:[,，]?\s*(?:合唱|伴唱|和声|助唱))`)
	artistSepRe = regexp.MustCompile(`(?i)[&/、,;＋+]\s*|\s+x\s+`)
)

var variousNames = map[string]bool{}
var otherNames = map[string]bool{}

func init() {
	for _, x := range []string{"various artists", "variousartist", "va", "群星", "合辑", "精选集",
		"multiple artists", "群星演唱", "various", "群星合辑", "各种艺术家", "众艺人"} {
		variousNames[core.NormKey(x)] = true
	}
	for _, x := range []string{"", "unknown", "未知", "未知歌手", "佚名", "anonymous", "n/a", "none", "无", "其他"} {
		otherNames[core.NormKey(x)] = true
	}
}

type ArtistInfo struct {
	Main  string   `json:"main"`
	Key   string   `json:"key"`
	Raw   string   `json:"raw"`
	Feat  []string `json:"feat"`
	Kind  string   `json:"Kind"`
	Share float64  `json:"share"`
}

// ShortHash 生成稳定的歌手/专辑短 ID；换算法会破坏已有曲库关联。
func ShortHash(s string) string {
	h := sha1.Sum([]byte(s)) // #nosec G401 -- 稳定歌手/专辑 ID，非安全用途；换算法会破坏已有曲库关联
	return hex.EncodeToString(h[:])[:12]
}

func parseArtist(raw string) ArtistInfo {
	raw = strings.TrimSpace(raw)
	rawKey := core.NormKey(raw)
	if raw == "" || otherNames[rawKey] {
		return ArtistInfo{"其他", core.NormKey("其他"), raw, []string{}, "other", 0}
	}
	if variousNames[rawKey] {
		return ArtistInfo{"群星", core.NormKey("群星"), raw, []string{}, "various", 0}
	}
	head := featCutRe.Split(raw, -1)[0]
	if head == "" {
		head = raw
	}
	rest := raw
	if len(head) <= len(raw) {
		rest = raw[len(head):]
	}
	parts := []string{}
	for _, p := range artistSepRe.Split(head, -1) {
		if t := strings.TrimSpace(p); t != "" {
			parts = append(parts, t)
		}
	}
	main := raw
	if len(parts) > 0 {
		main = parts[0]
	}
	main = strings.Trim(main, " \t-—_·")
	if main == "" {
		main = raw
	}
	if variousNames[core.NormKey(main)] {
		return ArtistInfo{"群星", core.NormKey("群星"), raw, []string{}, "various", 0}
	}
	if otherNames[core.NormKey(main)] {
		main = "其他"
	}
	feat := []string{}
	if len(parts) > 1 {
		feat = append(feat, parts[1:]...)
	}
	for _, chunk := range featCutRe.Split(rest, -1) {
		for _, p := range artistSepRe.Split(chunk, -1) {
			// 前导「.」「，」要一起剪掉：featCutRe 里的 `feat\.?` 会因为 `\b`
			// 只能匹配到 "feat"、"周杰伦 feat. 费玉清" 就切出 ". 费玉清"。
			p = strings.Trim(p, " \t-—_·.,，。")
			if p == "" {
				continue
			}
			dup := false
			for _, f := range feat {
				if core.NormKey(f) == core.NormKey(p) {
					dup = true
					break
				}
			}
			if !dup {
				feat = append(feat, p)
			}
		}
	}
	Kind := "normal"
	if main == "群星" {
		Kind = "various"
	} else if main == "其他" {
		Kind = "other"
	}
	return ArtistInfo{main, core.NormKey(main), raw, feat, Kind, 0}
}

// ArtistNormKey 保留扫描层原有函数名，归一规则统一由 artistkey.Key 提供。
func ArtistNormKey(s string) string {
	return artistkey.Key(s)
}

var (
	seedAliasOnce sync.Once
	seedAliasNorm map[string]string
)

// builtinArtistAliases 把内置清单的别名按扫描口径归一化一次，之后复用。
// 清单是编译进二进制的，不会在运行中变化。
//
// 归一化会把不同艺人撞到同一个 key（例如 The Killers 的「杀手乐队」和
// Slayer 的「杀手」都会变成「杀手」）。这种情况必须整条跳过，不能按 map
// 遍历顺序「先到先得」——否则同一份曲库在两个进程里会归并成不同歌手。
func builtinArtistAliases() map[string]string {
	seedAliasOnce.Do(func() {
		// key -> 该写法可能指向的主名（按主名归一 key 去重）。
		votes := map[string]map[string]string{}
		for alias, primaries := range seed.SeedAliasCandidates() {
			k := ArtistNormKey(alias)
			if k == "" {
				continue
			}
			for _, primary := range primaries {
				pk := ArtistNormKey(primary)
				if pk == "" {
					continue
				}
				// 自映射（如「阿黛尔 → Adele」归一后相同）也要记一票：
				// 别的艺人把同一写法当别名时，这里才能发现冲突；后续单票自映射
				// 会被跳过，不会产生多余的归并项。
				if votes[k] == nil {
					votes[k] = map[string]string{}
				}
				votes[k][pk] = primary
			}
		}
		seedAliasNorm = map[string]string{}
		for k, primaries := range votes {
			// 一个写法只能对应一位主名；有多个候选时说明清单本身有歧义，
			// 宁可不归并，也不要把两位艺人随机合成一位。
			if len(primaries) != 1 {
				continue
			}
			for _, primary := range primaries {
				if ArtistNormKey(primary) == k {
					// 只有主名自己声明过这个写法，没有归并价值。
					continue
				}
				seedAliasNorm[k] = primary
			}
		}
	})
	return seedAliasNorm
}

func loadArtistAliasMap() map[string]string {
	m := map[string]string{}
	snap := store.LoadConfigSnapshot()
	// 手工别名优先：用户写过的对照不能被内置清单覆盖。
	for _, raw := range snap.ArtistAliases {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		idx := strings.IndexAny(line, "=＝")
		if idx <= 0 {
			continue
		}
		alias := strings.TrimSpace(strings.Trim(line[:idx], " \t-—_·"))
		canonical := strings.TrimSpace(strings.Trim(line[idx+1:], " \t-—_·"))
		if alias == "" || canonical == "" {
			continue
		}
		m[ArtistNormKey(alias)] = canonical
		m[ArtistNormKey(canonical)] = canonical
	}
	// 自动套用内置清单：标签一个写中文、一个写英文时自动归到同一位歌手。
	// 配置里没有这一项时默认开启；用户显式关掉才跳过。
	if snap.ArtistAliasSeed {
		for k, primary := range builtinArtistAliases() {
			if _, exists := m[k]; !exists {
				m[k] = primary
			}
		}
	}
	return m
}

func ArtistMainOf(raw string) string {
	return parseArtist(raw).Main
}

func ArtistFeatOf(raw string) []string {
	return parseArtist(raw).Feat
}

func canonicalArtistName(name string, aliases map[string]string) string {
	key := ArtistNormKey(name)
	if c := aliases[key]; c != "" {
		return c
	}
	return strings.TrimSpace(name)
}

type albumArtistTrack struct {
	AlbumArtistTag string
	ArtistMain     string
	Artist         string
	AlbumArtist    string
}

// AlbumArtistOf 按真实 AlbumArtist 标签优先投票，否则退回曲目演唱者投票。
func AlbumArtistOf(tracks []model.Track, aliases map[string]string) ArtistInfo {
	fields := make([]albumArtistTrack, 0, len(tracks))
	for _, t := range tracks {
		fields = append(fields, albumArtistTrack{
			AlbumArtistTag: t.AlbumArtistTag,
			ArtistMain:     t.ArtistMain,
			Artist:         t.Artist,
			AlbumArtist:    t.AlbumArtist,
		})
	}
	return albumArtistOfFields(fields, aliases)
}

func albumArtistOfFields(tracks []albumArtistTrack, aliases map[string]string) ArtistInfo {
	// 真实 AlbumArtist 标签优先。以前这里直接拿每首曲目的演唱者投票，
	// 同一张合集里只要主唱占比高，就会把整张专辑挂到错误的歌手名下。
	if info, ok := albumArtistByTag(tracks, aliases); ok {
		return info
	}
	return albumArtistByTracks(tracks, aliases)
}

// albumArtistByTag 按 AlbumArtist 标签投票，带占比门槛。ok=false 表示票数不够，
// 退回按曲目 artist 投票，别让单点标签劫持整张专辑。
func albumArtistByTag(tracks []albumArtistTrack, aliases map[string]string) (ArtistInfo, bool) {
	tagCounts := map[string]int{}
	tagDisplay := map[string]string{}
	tagTotal := 0
	for _, t := range tracks {
		tag := strings.TrimSpace(t.AlbumArtistTag)
		if tag == "" {
			continue
		}
		main := canonicalArtistName(parseArtist(tag).Main, aliases)
		k := ArtistNormKey(main)
		if k == "" {
			continue
		}
		tagCounts[k]++
		tagTotal++
		if _, ok := tagDisplay[k]; !ok {
			tagDisplay[k] = main
		}
	}
	if tagTotal == 0 {
		return ArtistInfo{}, false
	}
	topKey, topN := voteTop(tagCounts)
	// 占比按「整张专辑曲目数」算，而不是只按「带标签的曲目数」：12 首里只有
	// 1 首带 AlbumArtist 时 tagTotal 也是 1，按 tagTotal 算占比恒为 100%，
	// 门槛形同虚设。
	share := float64(topN) / float64(len(tracks))
	if share > 1 {
		share = 1
	}
	// 标签投票必须有占比门槛：一张 12 首的专辑里只要 1 首带了
	// AlbumArtist="Various Artists" 之类的残留标签，以前那一票就能决定整张
	// 专辑的 album_artist → album_id 变化 → 旧卡的匹配结果、封面、年份全部
	// 失联，专辑还会从左树真实歌手挪到「群星」下。
	// 「群星 / 其他」本身是弱证据，只有压倒性多数时才采信。
	weak := topKey == ArtistNormKey("群星") || topKey == ArtistNormKey("其他")
	if !weak && share >= 0.6 {
		main := tagDisplay[topKey]
		if main == "" {
			main = "其他"
		}
		Kind := "normal"
		if main == "其他" {
			Kind = "other"
		}
		return ArtistInfo{main, topKey, "", []string{}, Kind, share}, true
	}
	if weak && share >= 0.9 {
		if topKey == ArtistNormKey("群星") {
			return ArtistInfo{"群星", topKey, "", []string{}, "various", share}, true
		}
		return ArtistInfo{"其他", topKey, "", []string{}, "other", share}, true
	}
	return ArtistInfo{}, false
}

// albumArtistByTracks 退回按曲目 artist 投票：先看 artist_main，其次 artist，
// 再其次 album_artist。
func albumArtistByTracks(tracks []albumArtistTrack, aliases map[string]string) ArtistInfo {
	counts := map[string]int{}
	display := map[string]string{}
	total := 0
	for _, t := range tracks {
		main := strings.TrimSpace(t.ArtistMain)
		if main == "" {
			p := parseArtist(t.Artist)
			if t.Artist == "" {
				p = parseArtist(t.AlbumArtist)
			}
			main = p.Main
		}
		main = canonicalArtistName(main, aliases)
		k := ArtistNormKey(main)
		if k == "" {
			continue
		}
		counts[k]++
		total++
		if _, ok := display[k]; !ok {
			display[k] = main
		}
	}
	if total == 0 {
		return ArtistInfo{"其他", ArtistNormKey("其他"), "", []string{}, "other", 0}
	}
	topKey, topN := voteTop(counts)
	share := float64(topN) / float64(total)
	distinct := len(counts)
	Kind := "normal"
	if (distinct >= 3 && share < 0.5) || (distinct >= 2 && share < 0.25) {
		return ArtistInfo{"群星", ArtistNormKey("群星"), "", []string{}, "various", share}
	}
	if topKey == ArtistNormKey("群星") {
		return ArtistInfo{"群星", topKey, "", []string{}, "various", share}
	}
	if topKey == ArtistNormKey("其他") && distinct > 1 {
		return ArtistInfo{"其他", topKey, "", []string{}, "other", share}
	}
	if topKey == ArtistNormKey("其他") {
		Kind = "other"
	}
	main := display[topKey]
	if main == "" {
		main = "其他"
	}
	return ArtistInfo{main, topKey, "", []string{}, Kind, share}
}

// voteTop 取票数最高的键；同票时取字典序小者，保证结果稳定（map 遍历是随机的）。
func voteTop(counts map[string]int) (string, int) {
	topKey, topN := "", 0
	for k, n := range counts {
		if n > topN || (n == topN && k < topKey) {
			topKey, topN = k, n
		}
	}
	return topKey, topN
}

// normalizeFallbackAlbumNames 在生成 album_id 之前，把同一目录内走「未分类专辑」
// 兜底名的曲目归并到该目录的真实专辑名。
//
// 背景：album_id 由 album_dir + album_name 分组决定。同一目录下部分曲目有 album
// 标签（《25》），个别缺标签的曲目被 AlbumDisplayName 标成「未分类专辑（目录名）」，
// 于是生成两个 album_id、页面拆成两张卡；即便给两组选了同一个平台版本，底层
// album_id 仍不同。这里从源头把兜底名统一到真实名，而不是只在视图层遮掩。
//
// 安全边界：
//   - 只在同目录内既有兜底名、又有真实名时才归并；
//   - 真实名取该目录曲目数最多者（缺标签曲目是少数派）；
//   - 一个目录下确有两张不同真实专辑时不动，避免误合并。
//
// NormalizeFallbackAlbumNames 导出给标签编辑重算：重算视图也要先做与扫描
// 相同的「未分类专辑」兜底名归并，否则组内投票成员和扫描不一致，算出的
// album_id 与下次扫描不同（先裂后合）。会就地修改传入曲目的 album_name /
// album_display，调用方必须传副本，不要直接传曲库内存里的对象。
func NormalizeFallbackAlbumNames(tracks []model.Track) {
	normalizeFallbackAlbumNamesBy(len(tracks),
		func(i int) string { return AlbumDirOf(tracks[i]) },
		func(i int) string { return tracks[i].AlbumName },
		func(i int, target string) {
			tracks[i].AlbumName = target
			tracks[i].AlbumDisplay = target
		})
}

// normalizeFallbackAlbumNamesBy 是兜底专辑名归并的唯一算法实现。
func normalizeFallbackAlbumNamesBy(n int, dirAt, nameAt func(int) string, setAt func(int, string)) {
	byDir := map[string][]int{}
	order := []string{}
	for i := 0; i < n; i++ {
		dir := dirAt(i)
		if dir == "" {
			// album_dir 与 path 都为空，没有可靠的分组依据，保持原样。
			continue
		}
		if _, ok := byDir[dir]; !ok {
			order = append(order, dir)
		}
		byDir[dir] = append(byDir[dir], i)
	}
	for _, dir := range order {
		items := byDir[dir]
		realCount := map[string]int{}
		for _, idx := range items {
			name := nameAt(idx)
			if name == "" || strings.HasPrefix(name, "未分类专辑") {
				continue
			}
			realCount[name]++
		}
		if len(realCount) == 0 {
			// 整个目录都是兜底名：它们本来就聚成一组，无需归并。
			continue
		}
		target, best := "", 0
		for name, c := range realCount {
			if c > best || (c == best && name < target) {
				target, best = name, c
			}
		}
		for _, idx := range items {
			name := nameAt(idx)
			if name == "" || strings.HasPrefix(name, "未分类专辑") {
				setAt(idx, target)
			}
		}
	}
}

// AlbumDirOf 返回专辑分组用的目录键：album_dir 有值就 Clean，空值退回曲目
// 所在目录。标签编辑重算与扫描必须共用这一口径，否则老库里的空值/非规范
// 写法会让编辑后算出的 album_id 与下次扫描不同。
func AlbumDirOf(t model.Track) string {
	if t.AlbumDir != "" {
		return filepath.Clean(t.AlbumDir)
	}
	if t.Path != "" {
		return filepath.Dir(t.Path)
	}
	return ""
}

// albumAssignKey 是专辑归组写入曲目的字段集合，用于判断一次重新归组是否
// 真的改了这首曲目（复用曲目也要据此落盘）。
type albumAssignKey struct {
	artistID, albumID, albumArtist, kind, albumName, albumDisplay string
	share                                                         float64
	single                                                        bool
}

func albumAssignKeyOf(t model.Track) albumAssignKey {
	return albumAssignKey{
		artistID:     t.ArtistID,
		albumID:      t.AlbumID,
		albumArtist:  t.AlbumArtist,
		kind:         t.AlbumArtistKind,
		albumName:    t.AlbumName,
		albumDisplay: t.AlbumDisplay,
		share:        t.AlbumArtistShare,
		single:       t.IsSingle,
	}
}

// assignAlbumArtistsMark 按专辑分组重新推断整组共享字段，并通过 mark 回调登记
// 实际发生变化的曲目。复用曲目（签名未变）同样可能因为别名表、地区规则或
// 同专辑新增曲目而换歌手/专辑，不登记就会「扫描结果对了但库不更新」。
func assignAlbumArtistsMark(tracks []model.Track, mark func(id string)) {
	aliases := loadArtistAliasMap()
	before := make([]albumAssignKey, len(tracks))
	for i := range tracks {
		before[i] = albumAssignKeyOf(tracks[i])
	}
	NormalizeFallbackAlbumNames(tracks)
	groups := map[string][]int{}
	order := []string{}
	for i := range tracks {
		key := AlbumDirOf(tracks[i]) + "\x00" + tracks[i].AlbumName
		if _, ok := groups[key]; !ok {
			order = append(order, key)
		}
		groups[key] = append(groups[key], i)
	}
	for _, key := range order {
		idxs := groups[key]
		items := make([]model.Track, 0, len(idxs))
		for _, idx := range idxs {
			items = append(items, tracks[idx])
		}
		g := albumGroupInfo(items, aliases)
		for _, idx := range idxs {
			t := &tracks[idx]
			t.ArtistID = g.ArtistID
			t.AlbumID = g.AlbumID
			t.AlbumArtist = g.AlbumArtist
			t.AlbumArtistKind = g.Kind
			t.AlbumArtistShare = g.Share
			t.SetAlbumArtistKind(g.Kind)
			t.SetAlbumArtistShare(g.Share)
			t.SetIsSingle(g.Single)
		}
	}
	if mark == nil {
		return
	}
	for i := range tracks {
		if albumAssignKeyOf(tracks[i]) != before[i] {
			mark(tracks[i].ID)
		}
	}
}

// AlbumGroupInfo 是一组曲目（同一 {album_dir, album_name} 分组）按扫描口径
// 得到的整组共享字段。artist_id 与 album_id 同源（都由组内投票出的专辑艺人
// 键派生），标签编辑重算必须一起更新——song 级操作按 t["artist_id"] 过滤
// （按歌手批量下载歌词 / 修复 / 重试），只改 album_id 会让这些歌漏掉，
// 要等下次扫描才自愈。
type AlbumGroupInfo struct {
	AlbumID     string
	ArtistID    string
	AlbumArtist string
	Kind        string
	Share       float64
	Single      bool
}

// AlbumGroupInfoOf 按扫描口径计算一组曲目的共享字段（内部加载歌手别名表）。
// 与 assignAlbumArtists 共用 albumGroupInfo，保证两条路径的公式不可能漂移。
func AlbumGroupInfoOf(items []model.Track) AlbumGroupInfo {
	return albumGroupInfo(items, loadArtistAliasMap())
}

// albumGroupInfo 用已加载的别名表计算整组共享字段（扫描与标签编辑重算共用）。
func albumGroupInfo(items []model.Track, aliases map[string]string) AlbumGroupInfo {
	if len(items) == 0 {
		return AlbumGroupInfo{}
	}
	a := AlbumArtistOf(items, aliases)
	albumName := items[0].AlbumName
	hasAlbumArtistTag := false
	for _, t := range items {
		if strings.TrimSpace(t.AlbumArtistTag) != "" {
			hasAlbumArtistTag = true
			break
		}
	}
	return albumGroupInfoFrom(a, albumName, hasAlbumArtistTag, len(items))
}

func albumGroupInfoFrom(a ArtistInfo, albumName string, hasAlbumArtistTag bool, count int) AlbumGroupInfo {
	return AlbumGroupInfo{
		AlbumID:     ShortHash(artistkey.GroupKey(a.Key) + "|" + artistkey.GroupKey(albumName)),
		ArtistID:    ShortHash(artistkey.GroupKey(a.Key)),
		AlbumArtist: a.Main,
		Kind:        a.Kind,
		Share:       a.Share,
		// 没有专辑艺术家标签的单轨目录按「单曲」处理，前端单独挂在歌手下面。
		Single: count == 1 && !hasAlbumArtistTag,
	}
}

// Parse 解析歌手标签为 ArtistInfo。
func Parse(raw string) ArtistInfo { return parseArtist(raw) }

// NormKey 是歌手归一化键。
func NormKey(s string) string { return ArtistNormKey(s) }

// BuiltinAliases 返回内置歌手别名表。
func BuiltinAliases() map[string]string { return builtinArtistAliases() }

// LoadAliasMap 合并手工别名与内置别名清单。
func LoadAliasMap() map[string]string { return loadArtistAliasMap() }

// MainOf 返回歌手标签的主艺人。
func MainOf(raw string) string { return ArtistMainOf(raw) }

// FeatOf 返回歌手标签的合作艺人。
func FeatOf(raw string) []string { return ArtistFeatOf(raw) }

// CanonicalName 按别名表归一歌手名。
func CanonicalName(name string, aliases map[string]string) string {
	return canonicalArtistName(name, aliases)
}

// AssignAlbumArtistsMark 按专辑分组重新推断共享字段，并通过 mark 登记变化曲目。
func AssignAlbumArtistsMark(tracks []model.Track, mark func(id string)) {
	assignAlbumArtistsMark(tracks, mark)
}
