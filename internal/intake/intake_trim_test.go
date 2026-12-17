package intake

// 账本超限裁剪：未结案优先，但顺序必须还是「最新在前」，否则同一目标路径
// 有多条记录时 FindByDst 会拿到较旧的那条。
import "testing"

func TestTrimEntriesKeepsNewestFirst(t *testing.T) {
	// 构造 1200+ 条：最新在前，且 placed 记录夹在中间（旧的 placed 在尾部）。
	var in []Entry
	for i := 0; i < maxEntries+40; i++ {
		st := StatusArchived
		if i%50 == 0 {
			st = StatusPlaced
		}
		in = append(in, Entry{Status: st, Dst: string(rune('a' + i%26))})
	}
	out := trimEntries(in)
	if len(out) != maxEntries {
		t.Fatalf("应裁到 %d 条，实际 %d", maxEntries, len(out))
	}
	// 顺序保持：输出必须是输入的子序列（按原下标递增）。
	idx := 0
	for _, e := range out {
		for idx < len(in) && in[idx].Dst != e.Dst || in[idx].Status != e.Status {
			idx++
		}
		if idx >= len(in) {
			t.Fatalf("输出顺序被打乱：%v", e)
		}
		idx++
	}
	// 未结案的记录一条都不能少：本用例里有 25 条 placed，都在上限之内。
	placed := 0
	for _, e := range out {
		if e.Status == StatusPlaced {
			placed++
		}
	}
	if placed != 25 {
		t.Fatalf("placed 记录应全保留（25 条），实际 %d", placed)
	}
}
