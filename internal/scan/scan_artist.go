package scan

import (
	"path/filepath"
	"strings"
	"sync"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/seed"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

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

// ArtistNormKey 先做繁转简再按分组规则归一，保证「張學友」和「张学友」落到同一个 key。
// 再统一常见乐队后缀和英文冠词：「黑豹 / 黑豹乐队」「Beyond / The Beyond」
// 会落到同一个 key。中英文名、艺名这种字面完全无关的写法没有可靠规律，
// 只能靠 config.json 里的 artist_aliases 手工合并。
func ArtistNormKey(s string) string {
	s = strings.TrimSpace(s)
	k := groupKey(core.ToSimplified(s))
	for {
		changed := false
		if strings.HasPrefix(k, "the") && len([]rune(k)) > 3 {
			k = strings.TrimPrefix(k, "the")
			changed = true
		}
		for _, suffix := range []string{"乐队组合", "乐团组合", "合唱团", "乐队", "乐团", "组合", "band", "group", "orchestra"} {
			// 去掉后缀后至少留两个字符：否则「信乐团」会归一成「信」，
			// 与苏见信的艺名「信」撞车，乐团和主唱再也分不开。
			if strings.HasSuffix(k, suffix) && len([]rune(k)) > len([]rune(suffix))+1 {
				k = strings.TrimSuffix(k, suffix)
				changed = true
			}
		}
		if !changed {
			break
		}
	}
	return k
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
			AlbumArtistTag: core.Str(t.Extra["album_artist_tag"]),
			ArtistMain:     core.Str(t.Extra["artist_main"]),
			Artist:         t.Artist,
			AlbumArtist:    t.AlbumArtist,
		})
	}
	return albumArtistOfFields(fields, aliases)
}

func albumArtistOfRaw(tracks []map[string]any, aliases map[string]string) ArtistInfo {
	fields := make([]albumArtistTrack, 0, len(tracks))
	for _, t := range tracks {
		fields = append(fields, albumArtistTrack{
			AlbumArtistTag: core.Str(t["album_artist_tag"]),
			ArtistMain:     core.Str(t["artist_main"]),
			Artist:         core.Str(t["artist"]),
			AlbumArtist:    core.Str(t["album_artist"]),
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
func normalizeFallbackAlbumNames(tracks []map[string]any) {
	normalizeFallbackAlbumNamesBy(len(tracks),
		func(i int) string { return albumDirOfRaw(tracks[i]) },
		func(i int) string { return core.Str(tracks[i]["album_name"]) },
		func(i int, target string) {
			tracks[i]["album_name"] = target
			tracks[i]["album_display"] = target
		})
}

// NormalizeFallbackAlbumNames 导出给标签编辑重算：重算视图也要先做与扫描
// 相同的「未分类专辑」兜底名归并，否则组内投票成员和扫描不一致，算出的
// album_id 与下次扫描不同（先裂后合）。会就地修改传入曲目的 album_name /
// album_display，调用方必须传副本，不要直接传曲库内存里的对象。
func NormalizeFallbackAlbumNames(tracks []model.Track) {
	normalizeFallbackAlbumNamesBy(len(tracks),
		func(i int) string { return AlbumDirOf(tracks[i]) },
		func(i int) string { return core.Str(tracks[i].Extra["album_name"]) },
		func(i int, target string) {
			tracks[i].SetExtra("album_name", target)
			tracks[i].SetExtra("album_display", target)
		})
}

// normalizeFallbackAlbumNamesBy 是兜底专辑名归并的唯一算法实现，
// raw 扫描管线与类型化公开接口共用，避免两套口径漂移。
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

func albumDirOfRaw(t map[string]any) string {
	if ad := core.Str(t["album_dir"]); ad != "" {
		return filepath.Clean(ad)
	}
	if p := core.Str(t["path"]); p != "" {
		return filepath.Dir(p)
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

func albumAssignKeyOf(t map[string]any) albumAssignKey {
	return albumAssignKey{
		artistID:     core.Str(t["artist_id"]),
		albumID:      core.Str(t["album_id"]),
		albumArtist:  core.Str(t["album_artist"]),
		kind:         core.Str(t["album_artist_kind"]),
		albumName:    core.Str(t["album_name"]),
		albumDisplay: core.Str(t["album_display"]),
		share:        core.NumOr(t["album_artist_share"], 0),
		single:       t["is_single"] == true,
	}
}

// assignAlbumArtistsMark 按专辑分组重新推断整组共享字段，并通过 mark 回调登记
// 实际发生变化的曲目。复用曲目（签名未变）同样可能因为别名表、地区规则或
// 同专辑新增曲目而换歌手/专辑，不登记就会「扫描结果对了但库不更新」。
func assignAlbumArtistsMark(tracks []map[string]any, mark func(id string)) {
	aliases := loadArtistAliasMap()
	before := make([]albumAssignKey, len(tracks))
	for i, t := range tracks {
		before[i] = albumAssignKeyOf(t)
	}
	normalizeFallbackAlbumNames(tracks)
	groups := map[string][]map[string]any{}
	order := []string{}
	for _, t := range tracks {
		key := albumDirOfRaw(t) + "\x00" + core.Str(t["album_name"])
		if _, ok := groups[key]; !ok {
			order = append(order, key)
		}
		groups[key] = append(groups[key], t)
	}
	for _, key := range order {
		items := groups[key]
		g := albumGroupInfo(items, aliases)
		for _, t := range items {
			t["artist_id"] = g.ArtistID
			t["album_id"] = g.AlbumID
			t["album_artist"] = g.AlbumArtist
			t["album_artist_kind"] = g.Kind
			t["album_artist_share"] = g.Share
			t["is_single"] = g.Single
		}
	}
	if mark == nil {
		return
	}
	for i, t := range tracks {
		if albumAssignKeyOf(t) != before[i] {
			mark(core.Str(t["id"]))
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
// 与 assignAlbumArtists 共用 albumGroupInfoFrom，保证两条路径的公式不可能漂移。
func AlbumGroupInfoOf(items []model.Track) AlbumGroupInfo {
	if len(items) == 0 {
		return AlbumGroupInfo{}
	}
	a := AlbumArtistOf(items, loadArtistAliasMap())
	albumName := core.Str(items[0].Extra["album_name"])
	hasAlbumArtistTag := false
	for _, t := range items {
		if strings.TrimSpace(core.Str(t.Extra["album_artist_tag"])) != "" {
			hasAlbumArtistTag = true
			break
		}
	}
	return albumGroupInfoFrom(a, albumName, hasAlbumArtistTag, len(items))
}

// albumGroupInfo 用已加载的别名表计算整组共享字段（扫描与标签编辑重算共用）。
func albumGroupInfo(items []map[string]any, aliases map[string]string) AlbumGroupInfo {
	if len(items) == 0 {
		return AlbumGroupInfo{}
	}
	a := albumArtistOfRaw(items, aliases)
	albumName := core.Str(items[0]["album_name"])
	hasAlbumArtistTag := false
	for _, t := range items {
		if strings.TrimSpace(core.Str(t["album_artist_tag"])) != "" {
			hasAlbumArtistTag = true
			break
		}
	}
	return albumGroupInfoFrom(a, albumName, hasAlbumArtistTag, len(items))
}

func albumGroupInfoFrom(a ArtistInfo, albumName string, hasAlbumArtistTag bool, count int) AlbumGroupInfo {
	return AlbumGroupInfo{
		AlbumID:     shortHash(groupKey(a.Key) + "|" + groupKey(albumName)),
		ArtistID:    shortHash(groupKey(a.Key)),
		AlbumArtist: a.Main,
		Kind:        a.Kind,
		Share:       a.Share,
		// 没有专辑艺术家标签的单轨目录按「单曲」处理，前端单独挂在歌手下面。
		Single: count == 1 && !hasAlbumArtistTag,
	}
}
