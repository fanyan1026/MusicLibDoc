package albummeta

// 槽位映射与版本贴合：本地曲目 ↔ 平台曲目对齐、按时长精修、版本匹配。
import (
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
func TrackSlotMap(tracks []map[string]any, meta map[string]any) (map[string]map[string]any, string) {
	songs := slotSongNames(meta)
	if len(songs) == 0 {
		return map[string]map[string]any{}, "no_songs"
	}
	smeta := metaSongMeta(meta)
	slots := slotIndex(songs)
	out := map[string]map[string]any{}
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
func slotSongNames(meta map[string]any) []string {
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
func slotInfo(songs []string, smeta []SongMeta, i int, how string) map[string]any {
	d := map[string]any{"no": i, "title": songs[i-1], "song_id": "", "duration": 0.0, "how": how}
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
func fillByBlocks(seq []map[string]any, songs []string, smeta []SongMeta, out map[string]map[string]any, used map[int]bool) int {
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
func fillByTitle(seq []map[string]any, songs []string, smeta []SongMeta, out map[string]map[string]any, used map[int]bool) int {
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
func fillByUniqueSlot(seq []map[string]any, songs []string, smeta []SongMeta, slots map[string][]int, out map[string]map[string]any, used map[int]bool) int {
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
	loc     []map[string]any
	smeta   []SongMeta
	songs   []string
	out     map[string]map[string]any
	byID    map[string]map[string]any
	owner   map[int]string
	changed int
}

// refineSlotsByDuration 给已映射的曲目找「标题相似且时长更贴」的槽位，必要时两首互换。
func refineSlotsByDuration(loc []map[string]any, smeta []SongMeta, songs []string, out map[string]map[string]any) int {
	r := &slotRefiner{loc: loc, smeta: smeta, songs: songs, out: out,
		byID: map[string]map[string]any{}, owner: map[int]string{}}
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
func (r *slotRefiner) refineOne(t map[string]any) {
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
func (r *slotRefiner) swapWith(id string, t map[string]any, i, curNo int) (string, bool) {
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
func (r *slotRefiner) durGap(t map[string]any, i int) float64 {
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
func (r *slotRefiner) cost(t map[string]any, i int) (float64, int) {
	g := r.durGap(t, i)
	if g > 999 {
		g = 999
	}
	return g, r.exactOf(t, i)
}

// exactOf 标题归一不一致时记 1（用于同代价下优先完全同名）。
func (r *slotRefiner) exactOf(t map[string]any, i int) int {
	if core.VerifySongKey(core.Str(t["title"])) == core.VerifySongKey(r.songs[i-1]) {
		return 0
	}
	return 1
}

// slotAt 构造 how=duration 的槽位记录。
func (r *slotRefiner) slotAt(i int) map[string]any {
	d := map[string]any{"no": i, "title": r.songs[i-1], "song_id": "", "duration": 0.0, "how": "duration"}
	if i-1 >= 0 && i-1 < len(r.smeta) {
		d["song_id"] = r.smeta[i-1].ID
		d["duration"] = r.smeta[i-1].Duration
	}
	return d
}

// metaSongMeta 解析平台曲目元信息（时长用于逐首比对）。
func metaSongMeta(meta map[string]any) []SongMeta {
	list, ok := meta["songs_meta"].([]interface{})
	if !ok {
		return nil
	}
	var smeta []SongMeta
	for _, x := range list {
		m, _ := x.(map[string]any)
		if m == nil {
			if mm, ok2 := x.(map[string]interface{}); ok2 {
				m = map[string]any(mm)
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
func orderTracksByNumber(tracks []map[string]any) []map[string]any {
	seq := make([]map[string]any, len(tracks))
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
func trackNoOf(t map[string]any) int {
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
