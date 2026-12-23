package intake

// 账本超限裁剪：未结案优先，但顺序必须还是「最新在前」，否则同一目标路径
// 有多条记录时 FindByDst 会拿到较旧的那条。
import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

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

// 超限批次写盘失败：裁剪只作用于写盘用的临时视图，失败后内存必须保留完整
// 批次，AddMany 回写失败状态才不会越界；恢复写盘后失败记录仍以 unknown 落盘。
func TestAddManyTrimWriteFailureKeepsMemoryInBounds(t *testing.T) {
	dir := t.TempDir()
	led, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	// 让目录创建成功但最终 rename 写 intake.json 失败：把目标文件占成非空目录。
	blocker := filepath.Join(dir, "intake.json")
	if err := os.MkdirAll(filepath.Join(blocker, "held"), 0o755); err != nil {
		t.Fatal(err)
	}
	batch := make([]Entry, maxEntries+50)
	for i := range batch {
		batch[i] = Entry{
			Source: SourceManual,
			Src:    fmt.Sprintf("src-%d", i),
			Dst:    fmt.Sprintf("dst-%d", i),
			Status: StatusPlaced,
		}
	}
	out, err := led.AddMany(batch)
	if err == nil {
		t.Fatal("写入目标被目录占住时应返回错误")
	}
	if len(out) != len(batch) || len(led.entries) != len(batch) {
		t.Fatalf("失败后内存应保留完整批次：out=%d mem=%d", len(out), len(led.entries))
	}
	for i := range batch {
		if out[i].Status != StatusUnknown || led.entries[i].Status != StatusUnknown {
			t.Fatalf("失败批次第 %d 条应降级为 unknown：out=%s mem=%s", i, out[i].Status, led.entries[i].Status)
		}
	}
	failedID := out[0].ID
	if err := os.RemoveAll(blocker); err != nil {
		t.Fatal(err)
	}
	if _, err := led.Add(Entry{Source: SourceManual, Src: "new-src", Dst: "new-dst", Status: StatusScanned}); err != nil {
		t.Fatalf("恢复写盘失败：%v", err)
	}
	if len(led.entries) != maxEntries {
		t.Fatalf("成功保存后应裁到上限 %d，实际 %d", maxEntries, len(led.entries))
	}
	reopened, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(reopened.entries) != maxEntries {
		t.Fatalf("重新加载后应保持上限 %d，实际 %d", maxEntries, len(reopened.entries))
	}
	if e, ok := reopened.FindByID(failedID); !ok || e.Status != StatusUnknown {
		t.Fatalf("失败批次记录应保留为 unknown 落盘：ok=%v entry=%+v", ok, e)
	}
}
