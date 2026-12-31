package albumslot

// Package albumslot 提供专辑槽位映射与版本贴合：本地曲目 ↔ 平台曲目对齐、按时长精修、版本匹配。

import (
	"sort"
	"strconv"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/naming"
)

type SongMeta = core.SongMeta

func runeLen(s string) int { return len([]rune(s)) }

// TrackSlot 是本地曲目对齐到的平台曲目槽位。
type TrackSlot struct {
	No       int     `json:"no"`
	Title    string  `json:"title"`
	SongID   string  `json:"song_id"`
	Duration float64 `json:"duration"`
	How      string  `json:"how"`
}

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

// 槽位映射结果类型：strong 为完整强对齐，weak 为部分/弱对齐，none 为有平台曲目表
// 但一首都没对上，no_songs 为平台曲目表本身为空。
const (
	slotKindStrong  = "strong"
	slotKindWeak    = "weak"
	slotKindNone    = "none"
	slotKindNoSongs = "no_songs"
)

// TrackSlotMap 等价 albummeta.track_slot_map：本地曲目对到平台曲目表槽位。
func TrackSlotMap(tracks []model.Track, meta model.Album) (map[string]TrackSlot, string) {
	songs := slotSongNames(meta)
	if len(songs) == 0 {
		return map[string]TrackSlot{}, slotKindNoSongs
	}
	smeta := metaSongMeta(meta)
	slots := slotIndex(songs)
	used := map[int]bool{}
	// 本地按音轨号排序，再依次做三段映射：块对齐 → 同名 → 唯一残留槽位。
	// 内部用排序后的下标作身份，避免重复/空 Track.ID 在 map 里互相覆盖；
	// 输出时再按 ID（空或冲突时回退 Path/序号）生成唯一键。
	seq := orderTracksByNumber(tracks)
	keys := slotKeys(seq)
	assigned := make([]bool, len(seq))
	slotsOut := make([]TrackSlot, len(seq))
	fillByBlocks(seq, songs, smeta, slotsOut, assigned, used)
	weak := fillByTitle(seq, songs, smeta, slotsOut, assigned, used)
	weak += fillByUniqueSlot(seq, songs, smeta, slots, slotsOut, assigned, used)
	if len(smeta) > 0 {
		refineSlotsByDuration(seq, smeta, songs, slotsOut, assigned)
	}
	out := make(map[string]TrackSlot, len(seq))
	mapped := 0
	for i, ok := range assigned {
		if !ok {
			continue
		}
		out[keys[i]] = slotsOut[i]
		mapped++
	}
	kind := slotKindNone
	if mapped == len(tracks) && weak == 0 {
		kind = slotKindStrong
	} else if mapped > 0 {
		kind = slotKindWeak
	}
	return out, kind
}

// slotKeys 为排序后的曲目生成输出 map 的唯一键：正常用 Track.ID，
// 空 ID 回退 Path，重复 ID/路径再追加序号，保证对齐结果不会被 map 覆盖。
func slotKeys(seq []model.Track) []string {
	keys := make([]string, len(seq))
	seen := make(map[string]bool, len(seq))
	for i, t := range seq {
		key := t.ID
		if key == "" {
			key = t.Path
		}
		if key == "" {
			key = "#" + strconv.Itoa(i)
		}
		if seen[key] {
			if p := t.Path; p != "" && !seen[p] {
				key = p
			} else {
				base := key
				for n := 1; ; n++ {
					cand := base + "#" + strconv.Itoa(n)
					if !seen[cand] {
						key = cand
						break
					}
				}
			}
		}
		seen[key] = true
		keys[i] = key
	}
	return keys
}

// slotSongNames 取平台曲目名列表，兼容 []interface{} 与 []string。
func slotSongNames(meta model.Album) []string {
	switch list := meta.Extra["songs"].(type) {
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
func slotInfo(songs []string, smeta []SongMeta, i int, how string) TrackSlot {
	slot := TrackSlot{No: i, Title: songs[i-1], How: how}
	if i-1 < len(smeta) {
		slot.SongID = smeta[i-1].ID
		slot.Duration = smeta[i-1].Duration
	}
	return slot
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
func fillByBlocks(seq []model.Track, songs []string, smeta []SongMeta, out []TrackSlot, assigned []bool, used map[int]bool) int {
	local := make([]string, len(seq))
	for i, t := range seq {
		local[i] = t.Title
	}
	n := 0
	for _, blk := range core.PyBlocks(elemsOf(local, seqIndexes(len(seq))), elemsOf(songs, seqIndexes(len(songs)))) {
		for k := 0; k < blk[2]; k++ {
			idx := blk[0] + k
			i := blk[1] + k + 1
			out[idx] = slotInfo(songs, smeta, i, "strong")
			assigned[idx] = true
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
func fillByTitle(seq []model.Track, songs []string, smeta []SongMeta, out []TrackSlot, assigned []bool, used map[int]bool) int {
	n := 0
	for idx, t := range seq {
		if assigned[idx] {
			continue
		}
		for i, s := range songs {
			no := i + 1
			if used[no] {
				continue
			}
			if similarTitle(t.Title, s) {
				out[idx] = slotInfo(songs, smeta, no, "weak")
				assigned[idx] = true
				used[no] = true
				n++
				break
			}
		}
	}
	return n
}

// fillByUniqueSlot 标题只剩一个空槽位时直接认领（weak）。
func fillByUniqueSlot(seq []model.Track, songs []string, smeta []SongMeta, slots map[string][]int, out []TrackSlot, assigned []bool, used map[int]bool) int {
	n := 0
	for idx, t := range seq {
		if assigned[idx] {
			continue
		}
		var cand []int
		for _, i := range slots[core.VerifySongKey(t.Title)] {
			if !used[i] {
				cand = append(cand, i)
			}
		}
		if len(cand) != 1 {
			continue
		}
		out[idx] = slotInfo(songs, smeta, cand[0], "weak")
		assigned[idx] = true
		used[cand[0]] = true
		n++
	}
	return n
}

// slotRefiner 是按时长精修槽位的过程状态。
type slotRefiner struct {
	loc      []model.Track
	smeta    []SongMeta
	songs    []string
	out      []TrackSlot
	assigned []bool
	owner    map[int]int
	changed  int
}

// refineSlotsByDuration 给已映射的曲目找「标题相似且时长更贴」的槽位，必要时两首互换。
func refineSlotsByDuration(loc []model.Track, smeta []SongMeta, songs []string, out []TrackSlot, assigned []bool) int {
	r := &slotRefiner{loc: loc, smeta: smeta, songs: songs, out: out, assigned: assigned,
		owner: map[int]int{}}
	for idx := range loc {
		if assigned[idx] {
			r.owner[out[idx].No] = idx
		}
	}
	for idx := range loc {
		r.refineOne(idx)
	}
	return r.changed
}

// refineOne 为单首曲目挑最优槽位；只在扫描结束后统一改 owner/out。
func (r *slotRefiner) refineOne(idx int) {
	t := r.loc[idx]
	curNo := 0
	if r.assigned[idx] {
		curNo = r.out[idx].No
	}
	bestNo, bestSwap := curNo, -1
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
		if !similarTitle(t.Title, r.songs[i-1]) {
			continue
		}
		g, exact := r.cost(t, i)
		c := [2]float64{g, float64(exact)}
		if bestCost != nil && !(c[0] < bestCost[0] || (c[0] == bestCost[0] && c[1] < bestCost[1])) {
			continue
		}
		swap, ok := r.swapWith(idx, t, i, curNo)
		if !ok {
			continue
		}
		bestNo, bestCost, bestSwap = i, &c, swap
	}
	if bestNo == 0 || bestNo == curNo {
		return
	}
	if bestSwap >= 0 {
		r.out[bestSwap] = r.slotAt(curNo)
		r.owner[curNo] = bestSwap
	} else if curNo > 0 && r.owner[curNo] == idx {
		delete(r.owner, curNo)
	}
	r.out[idx] = r.slotAt(bestNo)
	r.assigned[idx] = true
	r.owner[bestNo] = idx
	r.changed++
}

// swapWith 判断槽位 i 是否要靠互换腾出：被别的曲目占着且换过去对方也更好才算。
func (r *slotRefiner) swapWith(idx int, t model.Track, i, curNo int) (int, bool) {
	other, taken := r.owner[i]
	if !taken || other == idx {
		return -1, true
	}
	if curNo == 0 {
		return -1, false
	}
	o := r.loc[other]
	og, oexact := r.cost(o, curNo)
	cg, cexact := r.cost(o, i)
	if !(og < cg || (og == cg && float64(oexact) < float64(cexact))) {
		return -1, false
	}
	return other, true
}

// durGap 本地与平台时长差；任一缺失按 999（视为完全不可比）。
func (r *slotRefiner) durGap(t model.Track, i int) float64 {
	locD := t.Duration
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
func (r *slotRefiner) cost(t model.Track, i int) (float64, int) {
	g := r.durGap(t, i)
	if g > 999 {
		g = 999
	}
	return g, r.exactOf(t, i)
}

// exactOf 标题归一不一致时记 1（用于同代价下优先完全同名）。
func (r *slotRefiner) exactOf(t model.Track, i int) int {
	if core.VerifySongKey(t.Title) == core.VerifySongKey(r.songs[i-1]) {
		return 0
	}
	return 1
}

// slotAt 构造 how=duration 的槽位记录。
func (r *slotRefiner) slotAt(i int) TrackSlot {
	slot := TrackSlot{No: i, Title: r.songs[i-1], How: "duration"}
	if i-1 >= 0 && i-1 < len(r.smeta) {
		slot.SongID = r.smeta[i-1].ID
		slot.Duration = r.smeta[i-1].Duration
	}
	return slot
}

// metaSongMeta 解析平台曲目元信息（时长用于逐首比对）。
// 与 songs 列表保持同长度：缺项/畸形项写零值占位，避免后续槽位整体左移错配。
func metaSongMeta(meta model.Album) []SongMeta {
	list, ok := meta.Extra["songs_meta"].([]interface{})
	if !ok {
		return nil
	}
	smeta := make([]SongMeta, 0, len(list))
	for _, x := range list {
		m, _ := x.(map[string]any)
		if m == nil {
			smeta = append(smeta, SongMeta{})
			continue
		}
		smeta = append(smeta, SongMeta{ID: core.Str(m["id"]), Name: core.Str(m["name"]),
			Duration: core.NumOr(m["duration"], 0)})
	}
	return smeta
}

// orderTracksByNumber 按碟号、曲目号排序（号相同再看标题），返回副本，不改入参。
func orderTracksByNumber(tracks []model.Track) []model.Track {
	seq := make([]model.Track, len(tracks))
	copy(seq, tracks)
	sort.SliceStable(seq, func(i, j int) bool {
		di, dj := naming.DiscNo(seq[i].Disc), naming.DiscNo(seq[j].Disc)
		if di != dj {
			return di < dj
		}
		ni, nj := trackNoOf(seq[i]), trackNoOf(seq[j])
		if ni != nj {
			return ni < nj
		}
		return seq[i].Title < seq[j].Title
	})
	return seq
}

// trackNoOf 解析 track_no（支持 "7/12" 等写法）；解析不出按 0。
func trackNoOf(t model.Track) int {
	n, ok := naming.ParseTrackNo(t.TrackNo)
	if !ok {
		return 0
	}
	return n
}
