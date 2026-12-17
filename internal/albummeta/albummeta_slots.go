package albummeta

// 槽位映射与版本贴合：本地曲目 ↔ 平台曲目对齐、按时长精修、版本匹配。
import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

// similarTitle 等价 albummeta._similar_title。
func similarTitle(a, b string) bool {
	ka, kb := core.VerifySongKey(a), core.VerifySongKey(b)
	if ka == "" || kb == "" {
		return false
	}
	if ka == kb {
		return true
	}
	baseA, baseB := core.VerifySongKey(splitBracketHead(a)), core.VerifySongKey(splitBracketHead(b))
	if baseA != "" && baseA == baseB && runeLen(ka) >= 4 && runeLen(kb) >= 4 {
		return true
	}
	if runeLen(ka) >= 4 && runeLen(kb) >= 4 {
		return core.PSim(ka, kb) >= 0.86 || (baseA != "" && baseA == baseB)
	}
	return false
}
func splitBracketHead(s string) string {
	for i, r := range s {
		switch r {
		case '[', '(', '（', '【':
			return s[:i]
		}
	}
	return s
}

// TrackSlotMap 等价 albummeta.track_slot_map：本地曲目对到平台曲目表槽位。
func TrackSlotMap(tracks []Obj, meta Obj) (map[string]Obj, string) {
	songs := slotSongNames(meta)
	if len(songs) == 0 {
		return map[string]Obj{}, "no_songs"
	}
	smeta := metaSongMeta(meta)
	slots := slotIndex(songs)
	out := map[string]Obj{}
	used := map[int]bool{}
	// 本地按音轨号排序，再依次做三段映射：块对齐 → 同名 → 唯一残留槽位。
	seq := orderTracksByNumber(tracks)
	fillByBlocks(seq, songs, smeta, out, used)
	weak := fillByTitle(seq, songs, smeta, out, used)
	weak += fillByUniqueSlot(seq, songs, smeta, slots, out, used)
	if len(smeta) > 0 {
		refineSlotsByDuration(seq, smeta, songs, out)
	}
	kind := "goods"
	if len(out) == len(tracks) && weak == 0 {
		kind = "strong"
	} else if len(out) > 0 {
		kind = "weak"
	}
	return out, kind
}

// slotSongNames 取平台曲目名列表，兼容 []interface{} 与 []string。
func slotSongNames(meta Obj) []string {
	switch list := meta["songs"].(type) {
	case []interface{}:
		out := make([]string, 0, len(list))
		for _, x := range list {
			out = append(out, core.Str(x))
		}
		return out
	case []string:
		return list
	}
	return nil
}

// slotInfo 组装一个槽位记录：第 i 首（1 起）的名称、单曲 id 与时长。
func slotInfo(songs []string, smeta []SongMeta, i int, how string) Obj {
	d := Obj{"no": i, "title": songs[i-1], "song_id": "", "duration": 0.0, "how": how}
	if i-1 < len(smeta) {
		d["song_id"] = smeta[i-1].ID
		d["duration"] = smeta[i-1].Duration
	}
	return d
}

// slotIndex 把「归一曲名 → 槽位号」建成索引，同名多首都在里面。
func slotIndex(songs []string) map[string][]int {
	slots := map[string][]int{}
	for i, s := range songs {
		if k := core.VerifySongKey(s); k != "" {
			slots[k] = append(slots[k], i+1)
		}
	}
	return slots
}

// elemsOf 把标题归一后作为对齐序列的元素；归一出空串时用序号占位。
func elemsOf(src []string, indexes []string) []string {
	out := make([]string, len(src))
	for i, s := range src {
		k := core.VerifySongKey(s)
		if k == "" {
			k = indexes[i]
		}
		out[i] = k
	}
	return out
}

// fillByBlocks 用最长公共块把本地曲目与平台曲目整段对齐（strong）。
func fillByBlocks(seq []Obj, songs []string, smeta []SongMeta, out map[string]Obj, used map[int]bool) int {
	local := make([]string, len(seq))
	for i, t := range seq {
		local[i] = core.Str(t["title"])
	}
	n := 0
	for _, blk := range core.PyBlocks(elemsOf(local, seqIndexes(len(seq))), elemsOf(songs, seqIndexes(len(songs)))) {
		for k := 0; k < blk[2]; k++ {
			t := seq[blk[0]+k]
			i := blk[1] + k + 1
			out[core.Str(t["id"])] = slotInfo(songs, smeta, i, "strong")
			used[i] = true
			n++
		}
	}
	return n
}

// seqIndexes 生成 "0","1",… 作为归一失败时的占位元素。
func seqIndexes(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = strconv.Itoa(i)
	}
	return out
}

// fillByTitle 给块对齐没覆盖到的曲目按相似标题找未被占用的槽位（weak）。
func fillByTitle(seq []Obj, songs []string, smeta []SongMeta, out map[string]Obj, used map[int]bool) int {
	n := 0
	for _, t := range seq {
		if _, ok := out[core.Str(t["id"])]; ok {
			continue
		}
		for i, s := range songs {
			no := i + 1
			if used[no] {
				continue
			}
			if similarTitle(core.Str(t["title"]), s) {
				out[core.Str(t["id"])] = slotInfo(songs, smeta, no, "weak")
				used[no] = true
				n++
				break
			}
		}
	}
	return n
}

// fillByUniqueSlot 标题只剩一个空槽位时直接认领（weak）。
func fillByUniqueSlot(seq []Obj, songs []string, smeta []SongMeta, slots map[string][]int, out map[string]Obj, used map[int]bool) int {
	n := 0
	for _, t := range seq {
		if _, ok := out[core.Str(t["id"])]; ok {
			continue
		}
		var cand []int
		for _, i := range slots[core.VerifySongKey(core.Str(t["title"]))] {
			if !used[i] {
				cand = append(cand, i)
			}
		}
		if len(cand) != 1 {
			continue
		}
		out[core.Str(t["id"])] = slotInfo(songs, smeta, cand[0], "weak")
		used[cand[0]] = true
		n++
	}
	return n
}

// slotRefiner 是按时长精修槽位的过程状态。
type slotRefiner struct {
	loc     []Obj
	smeta   []SongMeta
	songs   []string
	out     map[string]Obj
	byID    map[string]Obj
	owner   map[int]string
	changed int
}

// refineSlotsByDuration 给已映射的曲目找「标题相似且时长更贴」的槽位，必要时两首互换。
func refineSlotsByDuration(loc []Obj, smeta []SongMeta, songs []string, out map[string]Obj) int {
	r := &slotRefiner{loc: loc, smeta: smeta, songs: songs, out: out,
		byID: map[string]Obj{}, owner: map[int]string{}}
	for _, t := range loc {
		id := core.Str(t["id"])
		r.byID[id] = t
		if s, ok := out[id]; ok {
			r.owner[int(core.NumOr(s["no"], 0))] = id
		}
	}
	for _, t := range loc {
		r.refineOne(t)
	}
	return r.changed
}

// refineOne 为单首曲目挑最优槽位；只在扫描结束后统一改 owner/out。
func (r *slotRefiner) refineOne(t Obj) {
	id := core.Str(t["id"])
	curNo := 0
	if cur, ok := r.out[id]; ok {
		curNo = int(core.NumOr(cur["no"], 0))
	}
	bestNo, bestSwap := curNo, ""
	var bestCost *[2]float64
	if curNo > 0 {
		g, exact := r.cost(t, curNo)
		bestCost = &[2]float64{g, float64(exact)}
	}
	// 扫描阶段只记录最佳方案；若边扫描边交换，后续候选会基于已被污染的
	// owner/out 继续计算，最终可能把两个本地曲目写到同一个平台槽位。
	for i := 1; i <= len(r.songs); i++ {
		if i == curNo || r.durGap(t, i) > 8 {
			continue
		}
		if !similarTitle(core.Str(t["title"]), r.songs[i-1]) {
			continue
		}
		g, exact := r.cost(t, i)
		c := [2]float64{g, float64(exact)}
		if bestCost != nil && !(c[0] < bestCost[0] || (c[0] == bestCost[0] && c[1] < bestCost[1])) {
			continue
		}
		swap, ok := r.swapWith(id, t, i, curNo)
		if !ok {
			continue
		}
		bestNo, bestCost, bestSwap = i, &c, swap
	}
	if bestNo == 0 || bestNo == curNo {
		return
	}
	if bestSwap != "" {
		r.out[bestSwap] = r.slotAt(curNo)
		r.owner[curNo] = bestSwap
	} else if curNo > 0 && r.owner[curNo] == id {
		delete(r.owner, curNo)
	}
	r.out[id] = r.slotAt(bestNo)
	r.owner[bestNo] = id
	r.changed++
}

// swapWith 判断槽位 i 是否要靠互换腾出：被别的曲目占着且换过去对方也更好才算。
func (r *slotRefiner) swapWith(id string, t Obj, i, curNo int) (string, bool) {
	other, taken := r.owner[i]
	if !taken || other == id {
		return "", true
	}
	o, ok := r.byID[other]
	if !ok || curNo == 0 {
		return "", false
	}
	og, oexact := r.cost(o, curNo)
	cg, cexact := r.cost(o, i)
	if !(og < cg || (og == cg && float64(oexact) < float64(cexact))) {
		return "", false
	}
	return other, true
}

// durGap 本地与平台时长差；任一缺失按 999（视为完全不可比）。
func (r *slotRefiner) durGap(t Obj, i int) float64 {
	locD := core.NumOr(t["duration"], 0)
	plD := 0.0
	if i-1 >= 0 && i-1 < len(r.smeta) {
		plD = r.smeta[i-1].Duration
	}
	if locD <= 0 || plD <= 0 {
		return 999.0
	}
	d := locD - plD
	if d < 0 {
		d = -d
	}
	return d
}

// cost 是「时长差 + 标题是否不完全相同」的二元代价，按字典序比。
func (r *slotRefiner) cost(t Obj, i int) (float64, int) {
	g := r.durGap(t, i)
	if g > 999 {
		g = 999
	}
	return g, r.exactOf(t, i)
}

// exactOf 标题归一不一致时记 1（用于同代价下优先完全同名）。
func (r *slotRefiner) exactOf(t Obj, i int) int {
	if core.VerifySongKey(core.Str(t["title"])) == core.VerifySongKey(r.songs[i-1]) {
		return 0
	}
	return 1
}

// slotAt 构造 how=duration 的槽位记录。
func (r *slotRefiner) slotAt(i int) Obj {
	d := Obj{"no": i, "title": r.songs[i-1], "song_id": "", "duration": 0.0, "how": "duration"}
	if i-1 >= 0 && i-1 < len(r.smeta) {
		d["song_id"] = r.smeta[i-1].ID
		d["duration"] = r.smeta[i-1].Duration
	}
	return d
}

// VersionFit 等价 albummeta.version_fit。
func VersionFit(tracks []Obj, meta Obj, durTol, durRatio float64) Obj {
	durTol, durRatio = fitTolerances(durTol, durRatio)
	songs := metaSongNames(meta)
	titles := localTitleList(tracks)
	base := Obj{"kind": "none", "mapped": 0, "local": len(titles), "remote": len(songs),
		"order_ok": false, "prefix": 0, "dur_ok": false, "dur_bad": []interface{}{}, "ratio": 0.0}
	if len(songs) == 0 || len(titles) == 0 {
		return base
	}
	smap, _ := TrackSlotMap(tracks, meta)
	smeta := metaSongMeta(meta)
	seq := orderTracksByNumber(tracks)
	nos := slotNumbers(seq, smap)
	mapped, orderOK, prefix := slotShape(nos)
	durBad, durChecked := durationIssues(seq, nos, smeta, durRatio, durTol)
	durOK := durChecked > 0 && len(durBad) == 0
	den := len(titles)
	if den < 1 {
		den = 1
	}
	res := Obj{
		"kind":   fitKind(mapped, len(titles), len(songs), orderOK, prefix, durOK, durBad),
		"mapped": mapped, "local": len(titles), "remote": len(songs),
		"order_ok": orderOK, "prefix": prefix, "dur_ok": durOK,
		"dur_bad": durBad, "ratio": core.RoundN(float64(mapped)/float64(den), 3),
	}
	res["extra"] = fitExtra(len(titles), len(songs))
	return res
}

// fitTolerances 补默认容差：绝对 3 秒、相对 4%。
func fitTolerances(durTol, durRatio float64) (float64, float64) {
	if durTol <= 0 {
		durTol = 3.0
	}
	if durRatio <= 0 {
		durRatio = 0.04
	}
	return durTol, durRatio
}

// metaSongNames 取平台曲目名列表。
func metaSongNames(meta Obj) []string {
	list, ok := meta["songs"].([]interface{})
	if !ok {
		return nil
	}
	songs := make([]string, 0, len(list))
	for _, x := range list {
		songs = append(songs, core.Str(x))
	}
	return songs
}

// localTitleList 取本地曲目标题（没有 title 时退到 name）。
func localTitleList(tracks []Obj) []string {
	titles := make([]string, 0, len(tracks))
	for _, t := range tracks {
		ti := core.Str(t["title"])
		if ti == "" {
			ti = core.Str(t["name"])
		}
		titles = append(titles, ti)
	}
	return titles
}

// metaSongMeta 解析平台曲目元信息（时长用于逐首比对）。
func metaSongMeta(meta Obj) []SongMeta {
	list, ok := meta["songs_meta"].([]interface{})
	if !ok {
		return nil
	}
	var smeta []SongMeta
	for _, x := range list {
		m, _ := x.(Obj)
		if m == nil {
			if mm, ok2 := x.(map[string]interface{}); ok2 {
				m = Obj(mm)
			}
		}
		if m == nil {
			continue
		}
		smeta = append(smeta, SongMeta{ID: core.Str(m["id"]), Name: core.Str(m["name"]),
			Duration: core.NumOr(m["duration"], 0)})
	}
	return smeta
}

// orderTracksByNumber 按曲目号排序（号相同再看标题），返回副本，不改入参。
func orderTracksByNumber(tracks []Obj) []Obj {
	seq := make([]Obj, len(tracks))
	copy(seq, tracks)
	sort.SliceStable(seq, func(i, j int) bool {
		ni, nj := trackNoOf(seq[i]), trackNoOf(seq[j])
		if ni != nj {
			return ni < nj
		}
		return core.Str(seq[i]["title"]) < core.Str(seq[j]["title"])
	})
	return seq
}

// trackNoOf 解析 track_no（去掉前导 0）；解析不出按 0。
func trackNoOf(t Obj) int {
	s := strings.TrimLeft(core.Str(t["track_no"]), "0")
	if s == "" {
		return 0
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0
	}
	return n
}

// slotNumbers 按排序后的顺序取每首对应的平台槽位号（未映射记 0）。
func slotNumbers(seq []Obj, smap map[string]Obj) []int {
	nos := make([]int, 0, len(seq))
	for _, t := range seq {
		if slot, ok := smap[core.Str(t["id"])]; ok {
			nos = append(nos, int(core.NumOr(slot["no"], 0)))
		} else {
			nos = append(nos, 0)
		}
	}
	return nos
}

// slotShape 算映射数、是否严格递增、以及从 1 开始连续的前缀长度。
func slotShape(nos []int) (mapped int, orderOK bool, prefix int) {
	for _, n := range nos {
		if n > 0 {
			mapped++
		}
	}
	orderOK = true
	for i := 0; i+1 < len(nos); i++ {
		if nos[i] > 0 && nos[i+1] > 0 && !(nos[i] < nos[i+1]) {
			orderOK = false
			break
		}
	}
	for _, n := range nos {
		if n != prefix+1 {
			break
		}
		prefix++
	}
	return mapped, orderOK, prefix
}

// durationIssues 逐首比时长，返回不符项（最多 8 条）与被检查过的条数。
func durationIssues(seq []Obj, nos []int, smeta []SongMeta, durRatio, durTol float64) ([]interface{}, int) {
	var durBad []interface{}
	checked := 0
	for i, t := range seq {
		n := nos[i]
		if n == 0 {
			continue
		}
		dur := core.NumOr(t["duration"], 0)
		ref := 0.0
		if n >= 1 && n <= len(smeta) {
			ref = smeta[n-1].Duration
		}
		if dur <= 0 || ref <= 0 {
			continue
		}
		checked++
		tol := durTol
		if ref*durRatio > tol {
			tol = ref * durRatio
		}
		diff := dur - ref
		if diff < 0 {
			diff = -diff
		}
		if diff > tol {
			name := core.Str(t["title"])
			if name == "" {
				name = core.Str(t["name"])
			}
			durBad = append(durBad, fmt.Sprintf("%s（本地 %.0fs / 平台 %.0fs）", name, dur, ref))
		}
	}
	if len(durBad) > 8 {
		durBad = durBad[:8]
	}
	return durBad, checked
}

// fitKind 判版本吻合类型：exact / subset / dur / diff / extra。
func fitKind(mapped, localN, remoteN int, orderOK bool, prefix int, durOK bool, durBad []interface{}) string {
	switch {
	case mapped < localN:
		if localN > remoteN {
			return "extra"
		}
		return "diff"
	case remoteN == localN:
		if orderOK && durOK {
			return "exact"
		}
		if len(durBad) > 0 {
			return "dur"
		}
		return "diff"
	case remoteN > localN:
		if orderOK && prefix >= localN-1 && durOK {
			return "subset"
		}
		return "diff"
	}
	return "extra"
}

// fitExtra 是本地比平台多的曲目数（不少时报 0）。
func fitExtra(localN, remoteN int) int {
	if localN > remoteN {
		return localN - remoteN
	}
	return 0
}
