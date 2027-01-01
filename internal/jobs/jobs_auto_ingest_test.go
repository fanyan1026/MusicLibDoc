package jobs

import (
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/intake"
	"github.com/fanyan1026/MusicLibDoc/internal/organize"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// writeTestWAV 造一个能通过 media.ReadAudio 的最小合法 WAV，用来走通落位成功路径。
func writeTestWAV(path string, seconds int) error {
	dataSize := 44100 * 2 * seconds
	buf := make([]byte, 0, 44+dataSize)
	put := func(s string) { buf = append(buf, []byte(s)...) }
	u32 := func(v uint32) {
		b := make([]byte, 4)
		binary.LittleEndian.PutUint32(b, v)
		buf = append(buf, b...)
	}
	u16 := func(v uint16) {
		b := make([]byte, 2)
		binary.LittleEndian.PutUint16(b, v)
		buf = append(buf, b...)
	}
	put("RIFF")
	u32(uint32(36 + dataSize))
	put("WAVE")
	put("fmt ")
	u32(16)
	u16(1)
	u16(1)
	u32(44100)
	u32(44100 * 2)
	u16(2)
	u16(16)
	put("data")
	u32(uint32(dataSize))
	buf = append(buf, make([]byte, dataSize)...)
	return os.WriteFile(path, buf, 0o644)
}

// 自动入库的闸门：缺标签/冲突/刚写完的文件一律不能进库。
func TestAutoIngestReadyGates(t *testing.T) {
	dir := t.TempDir()
	old := filepath.Join(dir, "old.flac")
	if err := os.WriteFile(old, []byte("not a real flac"), 0o644); err != nil {
		t.Fatal(err)
	}
	oldTime := time.Now().Add(-10 * time.Minute)
	if err := os.Chtimes(old, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	base := organize.Item{Src: old, Dst: filepath.Join(dir, "lib", "x.flac")}

	if !autoIngestReady(base, time.Minute) {
		t.Fatal("静置够久的正常条目应放行")
	}
	if autoIngestReady(base, time.Hour) {
		t.Fatal("未达到静置时间不应放行")
	}

	blocked := base
	blocked.Blocked = true
	if autoIngestReady(blocked, time.Minute) {
		t.Fatal("缺标签被 Blocked 的条目不应放行")
	}
	conflict := base
	conflict.Conflict = "exists"
	if autoIngestReady(conflict, time.Minute) {
		t.Fatal("同名冲突条目不应放行")
	}
	emptyDst := base
	emptyDst.Dst = ""
	if autoIngestReady(emptyDst, time.Minute) {
		t.Fatal("目标路径为空不应放行")
	}
}

func TestAutoIngestSkipsRevertedFile(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "undo.flac")
	if err := os.WriteFile(src, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(src, old, old); err != nil {
		t.Fatal(err)
	}
	reverted := map[string]intake.SourceStamp{intake.SourceKey(src): {At: time.Now().Unix()}}
	if !autoIngestWasReverted(src, reverted) {
		t.Fatal("撤销后未变化的文件必须跳过，否则用户撤销会被自动重新入库")
	}

	// 用户重新放了一份更新的同名文件：应允许再次自动入库。
	fresh := time.Now().Add(time.Minute)
	if err := os.Chtimes(src, fresh, fresh); err != nil {
		t.Fatal(err)
	}
	if autoIngestWasReverted(src, reverted) {
		t.Fatal("更新的同名文件不应被旧撤销记录永久拦住")
	}
	if autoIngestWasReverted(filepath.Join(dir, "never.flac"), reverted) {
		t.Fatal("没有撤销记录的路径不应跳过")
	}
}

func TestAutoIngestDelayBounds(t *testing.T) {
	cases := []struct {
		in   interface{}
		want int
	}{
		{float64(10), 30},
		{float64(120), 120},
		{float64(99999), 3600},
		{nil, 120},
	}
	for _, c := range cases {
		org := map[string]any{}
		if c.in != nil {
			org["auto_ingest_delay"] = c.in
		}
		if got := int(organize.ConfigFromSnapshot(store.ConfigFromObj(map[string]any{"organize": org})).AutoIngestDelay.Seconds()); got != c.want {
			t.Errorf("delay(%v) = %d, want %d", c.in, got, c.want)
		}
	}
}

// accept 的三条路径：撤销过的、还没静置够的、正常可处理的。
func TestAutoIngestAcceptBranches(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "accept.flac")
	if err := os.WriteFile(src, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(src, old, old); err != nil {
		t.Fatal(err)
	}
	item := organize.Item{Src: src, Dst: filepath.Join(dir, "lib", "accept.flac")}

	reverted := &autoIngestRun{reverted: map[string]intake.SourceStamp{intake.SourceKey(src): {At: time.Now().Unix()}}}
	if reverted.accept(item) || reverted.skipped != 1 {
		t.Fatalf("撤销过的条目应计入跳过：skipped=%d", reverted.skipped)
	}

	fresh := &autoIngestRun{delay: 2 * time.Hour}
	if fresh.accept(item) || fresh.skipped != 1 {
		t.Fatalf("未静置够的条目应计入跳过：skipped=%d", fresh.skipped)
	}

	ok := &autoIngestRun{delay: time.Minute}
	if !ok.accept(item) || ok.skipped != 0 {
		t.Fatalf("正常条目应放行：skipped=%d", ok.skipped)
	}
	if ok.accept(organize.Item{Src: src}) {
		t.Fatal("目标路径为空的条目不应放行")
	}
}

// 完整性闸门的三条早退路径：关闭校验、读不到文件、本轮解码预算用尽。
func TestAutoIngestIntegrityGateBranches(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "gate.flac")
	if err := os.WriteFile(src, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	item := organize.Item{Src: src, Dst: filepath.Join(dir, "lib", "gate.flac")}

	off := &autoIngestRun{verifyIntegrity: false}
	if ok, stop := off.integrityGate(item); !ok || stop {
		t.Fatalf("关闭校验时应直接放行：ok=%v stop=%v", ok, stop)
	}

	gone := &autoIngestRun{verifyIntegrity: true}
	if ok, stop := gone.integrityGate(organize.Item{Src: filepath.Join(dir, "missing.flac")}); ok || stop {
		t.Fatalf("读不到文件时不应放行也不应停止：ok=%v stop=%v", ok, stop)
	}
	if gone.failed != 1 {
		t.Fatalf("读不到文件应计入失败：failed=%d", gone.failed)
	}

	// 预算用尽要停止本轮，否则坏文件会占满预算把后面的正常文件饿死。
	spent := &autoIngestRun{verifyIntegrity: true, integrityChecks: autoIngestBatch}
	if ok, stop := spent.integrityGate(item); ok || !stop {
		t.Fatalf("预算用尽时应停止本轮：ok=%v stop=%v", ok, stop)
	}
}

// 同一文件同一签名只通知一次：坏文件每分钟重试不该反复刷通知。
func TestAutoIngestRecordFailNotifiesOnce(t *testing.T) {
	src := filepath.Join(t.TempDir(), "bad.flac")
	sig := integritySigOf(10, 20)

	r := &autoIngestRun{}
	r.recordFail(src, sig, "第一次", true)
	if r.failed != 1 || r.newFailed != 1 || r.firstFail != "第一次" {
		t.Fatalf("首次失败应计数并留下原因：failed=%d newFailed=%d first=%q", r.failed, r.newFailed, r.firstFail)
	}
	r.recordFail(src, sig, "第二次", true)
	if r.failed != 2 || r.newFailed != 1 || r.firstFail != "第一次" {
		t.Fatalf("同签名重复失败不应重复通知：failed=%d newFailed=%d first=%q", r.failed, r.newFailed, r.firstFail)
	}
	r.recordFail(src, sig, "第三次", false)
	if r.failed != 3 || r.newFailed != 1 {
		t.Fatalf("countNew=false 时只计数不去重：failed=%d newFailed=%d", r.failed, r.newFailed)
	}
}

// placeOne 的成功路径要同时做三件事：落位、登记补扫目录、写账本。
func TestAutoIngestPlaceOnePlacesAndRecords(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "inbox", "place.wav")
	if err := os.MkdirAll(filepath.Dir(src), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := writeTestWAV(src, 1); err != nil {
		t.Fatal(err)
	}
	dstDir := filepath.Join(root, "lib", "歌手", "专辑")
	item := organize.Item{
		Src:     src,
		DstDir:  dstDir,
		Dst:     filepath.Join(dstDir, "place.wav"),
		DstName: "place.wav",
	}

	ledDir := t.TempDir()
	led, err := intake.Open(ledDir)
	if err != nil {
		t.Fatal(err)
	}
	r := &autoIngestRun{led: led, res: &organize.CollectResult{Root: root}, deleteSource: false}
	r.placeOne(item)

	if r.placed != 1 || r.failed != 0 || r.skipped != 0 {
		t.Fatalf("应落位成功：placed=%d failed=%d skipped=%d 原因=%q", r.placed, r.failed, r.skipped, r.firstFail)
	}
	if _, err := os.Stat(item.Dst); err != nil {
		t.Fatalf("目标文件不存在：%v", err)
	}
	if _, err := os.Stat(src); err != nil {
		t.Fatal("未要求删源时源文件必须保留")
	}
	if !r.rescanDirs[filepath.Clean(dstDir)] {
		t.Fatalf("落位目录必须登记补扫，否则库里看不到这首：%v", r.rescanDirs)
	}
	entries := led.List(0, intake.SourceAuto, intake.StatusPlaced)
	if len(entries) != 1 || entries[0].Src != src || entries[0].Dst != item.Dst {
		t.Fatalf("账本应记下这条自动入库：%+v", entries)
	}
	if entries[0].DstHash == "" {
		t.Fatalf("落位记录应带目标内容哈希：%+v", entries[0])
	}
	if _, err := os.Stat(filepath.Join(ledDir, "intake.json.pending")); !os.IsNotExist(err) {
		t.Fatalf("账本保存成功后应清理预写日志：%v", err)
	}
}

// 移动前必须先把 begin 写入预写日志；日志写不进去时文件必须原地不动。
func TestAutoIngestPendingJournalWriteFailureBlocksMove(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "inbox", "journalfail.wav")
	if err := os.MkdirAll(filepath.Dir(src), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := writeTestWAV(src, 1); err != nil {
		t.Fatal(err)
	}
	dstDir := filepath.Join(root, "lib", "歌手", "专辑")
	item := organize.Item{Src: src, DstDir: dstDir, Dst: filepath.Join(dstDir, "journalfail.wav"), DstName: "journalfail.wav"}

	ledDir := t.TempDir()
	led, err := intake.Open(ledDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(ledDir, "intake.json.pending"), 0o755); err != nil {
		t.Fatal(err)
	}
	r := &autoIngestRun{led: led, res: &organize.CollectResult{Root: root}, deleteSource: false}
	r.placeOne(item)

	if _, err := os.Stat(src); err != nil {
		t.Fatalf("预写失败时源文件不得移动：%v", err)
	}
	if _, err := os.Stat(item.Dst); !os.IsNotExist(err) {
		t.Fatalf("预写失败时不得创建目标文件：%v", err)
	}
	if r.placed != 0 || r.failed != 1 || r.newFailed != 1 || !strings.Contains(r.firstFail, "预写日志") {
		t.Fatalf("预写失败应计失败并说明未移动：placed=%d failed=%d 原因=%q", r.placed, r.failed, r.firstFail)
	}
}

// 文件已落位但正式账本写盘失败：预写日志必须保留，重启打开账本时恢复为待核对，
// 且恢复条目的 ID/哈希与预写一致，旧同目标记录被作废。
func TestAutoIngestLedgerFailureLeavesPendingForRecovery(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "inbox", "recover.wav")
	if err := os.MkdirAll(filepath.Dir(src), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := writeTestWAV(src, 1); err != nil {
		t.Fatal(err)
	}
	dstDir := filepath.Join(root, "lib", "歌手", "专辑")
	dst := filepath.Join(dstDir, "recover.wav")
	item := organize.Item{Src: src, DstDir: dstDir, Dst: dst, DstName: "recover.wav"}

	ledDir := t.TempDir()
	led, err := intake.Open(ledDir)
	if err != nil {
		t.Fatal(err)
	}
	blocker := filepath.Join(ledDir, "intake.json")
	if err := os.Mkdir(blocker, 0o755); err != nil {
		t.Fatal(err)
	}
	r := &autoIngestRun{led: led, res: &organize.CollectResult{Root: root}, deleteSource: false}
	r.placeOne(item)
	if r.placed != 0 || r.failed != 1 || !strings.Contains(r.firstFail, "写入入库记录失败") {
		t.Fatalf("账本失败应计失败：placed=%d failed=%d 原因=%q", r.placed, r.failed, r.firstFail)
	}
	if _, err := os.Stat(filepath.Join(ledDir, "intake.json.pending")); err != nil {
		t.Fatalf("账本写盘失败必须保留预写日志：%v", err)
	}
	if err := os.Remove(blocker); err != nil {
		t.Fatal(err)
	}
	reopened, err := intake.Open(ledDir)
	if err != nil {
		t.Fatalf("重新打开账本失败：%v", err)
	}
	unknown := reopened.List(10, intake.SourceAuto, intake.StatusUnknown)
	if len(unknown) != 1 || unknown[0].Dst != dst || unknown[0].Src != src {
		t.Fatalf("预写日志应恢复为一条待核对记录：%+v", unknown)
	}
	if unknown[0].ID == "" || unknown[0].DstHash == "" || unknown[0].DstHash != unknown[0].Hash {
		t.Fatalf("恢复条目应保留 ID 与目标哈希：%+v", unknown[0])
	}
	if _, err := os.Stat(filepath.Join(ledDir, "intake.json.pending")); !os.IsNotExist(err) {
		t.Fatalf("恢复完成后应清理预写日志：%v", err)
	}
}

// 跳过/未知但目标未改动/明确失败都必须丢弃预写日志，否则每次跳过都会留下待核对垃圾。
func TestAutoIngestSettleDiscardsOrCommitsPending(t *testing.T) {
	ledDir := t.TempDir()
	led, err := intake.Open(ledDir)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	src := filepath.Join(root, "inbox", "conflict.wav")
	if err := os.MkdirAll(filepath.Dir(src), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := writeTestWAV(src, 1); err != nil {
		t.Fatal(err)
	}
	r := &autoIngestRun{led: led, res: &organize.CollectResult{Root: root}}
	r.placeOne(organize.Item{
		Src: src, DstDir: filepath.Join(root, "lib"), Dst: filepath.Join(root, "lib", "conflict.wav"),
		DstName: "conflict.wav", Conflict: "exists",
	})
	if r.skipped != 1 {
		t.Fatalf("冲突应跳过：skipped=%d", r.skipped)
	}
	if _, err := os.Stat(filepath.Join(ledDir, "intake.json.pending")); !os.IsNotExist(err) {
		t.Fatalf("跳过项应丢弃预写日志：%v", err)
	}

	st, err := os.Stat(src)
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := led.BeginPending(intake.Entry{
		Source: intake.SourceAuto, Src: src, Dst: filepath.Join(root, "lib", "unknown.wav"),
		Size: st.Size(), MTime: st.ModTime().UnixNano(), Status: intake.StatusPlaced,
	})
	if err != nil {
		t.Fatal(err)
	}
	unknownDst := prepared.Dst
	if err := os.MkdirAll(filepath.Dir(unknownDst), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(unknownDst, []byte("new-target"), 0o644); err != nil {
		t.Fatal(err)
	}
	it := organize.Item{Src: src, Dst: unknownDst}
	r.settlePlacementWithPending(it, integrityFailureSig{Size: st.Size(), MTime: st.ModTime().Unix()}, st.Size(), st.ModTime().UnixNano(),
		organize.Outcome{Status: organize.ExecUnknown, TargetMayBeNew: true, Note: "结果不明"}, prepared)
	got, _ := led.FindByID(prepared.ID)
	if got.Status != intake.StatusUnknown {
		t.Fatalf("unknown 应按预写 ID 落为待核对：%+v", got)
	}
	if _, err := os.Stat(filepath.Join(ledDir, "intake.json.pending")); !os.IsNotExist(err) {
		t.Fatalf("待核对记录落盘后应清理预写日志：%v", err)
	}

	prepared2, err := led.BeginPending(intake.Entry{
		Source: intake.SourceAuto, Src: src, Dst: filepath.Join(root, "lib", "failed.wav"),
		Size: st.Size(), MTime: st.ModTime().UnixNano(), Status: intake.StatusPlaced,
	})
	if err != nil {
		t.Fatal(err)
	}
	r.settlePlacementWithPending(organize.Item{Src: src, Dst: prepared2.Dst}, integrityFailureSig{Size: st.Size(), MTime: st.ModTime().Unix()},
		st.Size(), st.ModTime().UnixNano(), organize.Outcome{Status: organize.ExecFailed, Note: "权限不足"}, prepared2)
	if _, err := os.Stat(filepath.Join(ledDir, "intake.json.pending")); !os.IsNotExist(err) {
		t.Fatalf("明确失败项应丢弃预写日志：%v", err)
	}
}

// 自动入库在收集/落位期间 lease 失效（例如阻塞超 TTL 被回收）：不能再继续搬文件，
// 也不能把旧 lease 下的任务当成仍在持有槽位。
func TestAutoIngestStopsWhenLeaseExpired(t *testing.T) {
	resetScanSlotLeaseForTest()
	t.Cleanup(func() {
		scanSlotNowForTest = nil
		resetScanSlotLeaseForTest()
	})
	token, ok := ClaimScanSlot("auto-ingest")
	if !ok {
		t.Fatal("空闲时应能获取自动入库 lease")
	}
	oldNow := scanSlotNowForTest
	scanSlotNowForTest = func() time.Time { return time.Now().Add(scanSlotLeaseTTL + time.Minute) }
	t.Cleanup(func() { scanSlotNowForTest = oldNow })
	root := t.TempDir()
	var items []organize.Item
	for i := 0; i < 2; i++ {
		src := filepath.Join(root, "inbox", fmt.Sprintf("lease-%d.wav", i))
		if err := os.MkdirAll(filepath.Dir(src), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := writeTestWAV(src, 1); err != nil {
			t.Fatal(err)
		}
		dstDir := filepath.Join(root, "lib", "歌手", "专辑")
		items = append(items, organize.Item{
			Src: src, DstDir: dstDir, Dst: filepath.Join(dstDir, fmt.Sprintf("lease-%d.wav", i)),
			DstName: fmt.Sprintf("lease-%d.wav", i),
		})
	}
	led, err := intake.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	r := &autoIngestRun{
		led: led, res: &organize.CollectResult{Root: root, Items: items},
		deleteSource: false, leaseToken: token, leaseEnforced: true,
	}
	// 模拟 TTL 已过但清理器尚未跑：lease 判定必须立即失效，收集循环和 placeOne 都不得搬文件。
	if r.leaseValid() {
		t.Fatal("TTL 已过的自动入库 lease 不应继续有效")
	}
	r.collectLoop()
	r.placeOne(items[0])
	if r.placed != 0 || r.processed != 0 {
		t.Fatalf("lease 失效后不应落位：placed=%d processed=%d", r.placed, r.processed)
	}
	for _, it := range items {
		if _, err := os.Stat(it.Src); err != nil {
			t.Fatalf("lease 失效后源文件不应被移动：%v", err)
		}
		if _, err := os.Stat(it.Dst); !os.IsNotExist(err) {
			t.Fatalf("lease 失效后不应创建目标文件：%s", it.Dst)
		}
	}
	// 旧持有者迟到的释放不能清掉新任务接管的槽位。
	resetScanSlotLeaseForTest()
	next, ok := ClaimScanSlot("next-task")
	if !ok {
		t.Fatal("清理后新任务应能获取槽位")
	}
	ReleaseScanSlot("auto-ingest", token)
	if !ScanSlotHeld() || !ScanSlotLeaseValid("next-task", next) {
		t.Fatal("旧 auto-ingest 迟到释放不应影响新持有者")
	}
	ReleaseScanSlot("next-task", next)
}

// 文件落位成功但账本落盘失败：文件与补扫仍要保留，但不能计成 placed 成功，
// 必须计入 failed 并带出原因，通知里能看出这次入库没有记账。
func TestAutoIngestPlaceOneLedgerFailureCounted(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "inbox", "ledgerfail.wav")
	if err := os.MkdirAll(filepath.Dir(src), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := writeTestWAV(src, 1); err != nil {
		t.Fatal(err)
	}
	dstDir := filepath.Join(root, "lib", "歌手", "专辑")
	item := organize.Item{Src: src, DstDir: dstDir, Dst: filepath.Join(dstDir, "ledgerfail.wav"), DstName: "ledgerfail.wav"}

	ledDir := t.TempDir()
	led, err := intake.Open(ledDir)
	if err != nil {
		t.Fatal(err)
	}
	// 把 intake.json 占成目录，AtomicWrite 的 rename 会稳定失败（跨平台）。
	if err := os.Mkdir(filepath.Join(ledDir, "intake.json"), 0o755); err != nil {
		t.Fatal(err)
	}
	r := &autoIngestRun{led: led, res: &organize.CollectResult{Root: root}, deleteSource: false}
	r.placeOne(item)

	if _, err := os.Stat(item.Dst); err != nil {
		t.Fatalf("文件本身仍应落位：%v", err)
	}
	if !r.rescanDirs[filepath.Clean(dstDir)] {
		t.Fatalf("落位目录仍应登记补扫：%v", r.rescanDirs)
	}
	if r.placed != 0 || r.failed != 1 || r.newFailed != 1 || !strings.Contains(r.firstFail, "写入入库记录失败") {
		t.Fatalf("账本失败应计失败而非成功：placed=%d failed=%d newFailed=%d 原因=%q", r.placed, r.failed, r.newFailed, r.firstFail)
	}
}

// 源文件读不到要计失败；规划里已判定冲突的不能计失败（那是正常的跳过）。
func TestAutoIngestPlaceOneFailureAndSkip(t *testing.T) {
	root := t.TempDir()
	led, err := intake.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	r := &autoIngestRun{led: led, res: &organize.CollectResult{Root: root}}

	r.placeOne(organize.Item{
		Src:    filepath.Join(root, "gone.wav"),
		DstDir: filepath.Join(root, "lib"),
		Dst:    filepath.Join(root, "lib", "gone.wav"),
	})
	if r.failed != 1 || r.newFailed != 1 || r.firstFail == "" {
		t.Fatalf("源文件不存在的条目应计失败：failed=%d newFailed=%d 原因=%q", r.failed, r.newFailed, r.firstFail)
	}

	src := filepath.Join(root, "conflict.wav")
	if err := writeTestWAV(src, 1); err != nil {
		t.Fatal(err)
	}
	r.placeOne(organize.Item{
		Src:      src,
		DstDir:   filepath.Join(root, "lib"),
		Dst:      filepath.Join(root, "lib", "conflict.wav"),
		Conflict: "exists",
	})
	if r.skipped != 1 || r.failed != 1 {
		t.Fatalf("冲突条目应只计跳过：skipped=%d failed=%d", r.skipped, r.failed)
	}
}

// ExecUnknown 不能像普通跳过一样静默吞掉：它可能带着隐藏备份路径，需要提醒人工核对。
func TestAutoIngestSettlePlacementUnknownIsFailure(t *testing.T) {
	r := &autoIngestRun{}
	it := organize.Item{Src: filepath.Join(t.TempDir(), "inbox", "race.wav")}
	sig := integrityFailureSig{Size: 10, MTime: 20}
	r.settlePlacement(it, sig, 10, 20, organize.Outcome{
		Status: organize.ExecUnknown,
		Note:   "提交失败且原文件未能自动恢复；原文件已备份到 /tmp/backup.mldbak，请手动移回",
	})
	if r.failed != 1 || r.newFailed != 1 || r.skipped != 0 {
		t.Fatalf("unknown 应计失败并参与通知：failed=%d newFailed=%d skipped=%d", r.failed, r.newFailed, r.skipped)
	}
	if !strings.Contains(r.firstFail, "backup.mldbak") {
		t.Fatalf("失败原因应保留备份路径：%q", r.firstFail)
	}
	r.settlePlacement(it, sig, 10, 20, organize.Outcome{Status: organize.ExecSkipped, Note: "目标已存在"})
	if r.skipped != 1 || r.failed != 1 {
		t.Fatalf("普通跳过不应计失败：skipped=%d failed=%d", r.skipped, r.failed)
	}
}

// collectLoop 的两条停止路径：本批已满、本轮解码预算用尽。
func TestAutoIngestCollectLoopStops(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "loop.wav")
	if err := writeTestWAV(src, 1); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(src, old, old); err != nil {
		t.Fatal(err)
	}
	item := organize.Item{
		Src:     src,
		DstDir:  filepath.Join(dir, "lib"),
		Dst:     filepath.Join(dir, "lib", "loop.wav"),
		DstName: "loop.wav",
	}
	res := &organize.CollectResult{Root: dir, Items: []organize.Item{item}}

	full := &autoIngestRun{res: res, processed: autoIngestBatch}
	full.collectLoop()
	if full.processed != autoIngestBatch || full.skipped != 0 || full.placed != 0 {
		t.Fatalf("本批已满时不该再处理任何条目：processed=%d skipped=%d placed=%d", full.processed, full.skipped, full.placed)
	}

	spent := &autoIngestRun{res: res, verifyIntegrity: true, integrityChecks: autoIngestBatch, delay: time.Minute}
	spent.collectLoop()
	if spent.processed != 0 || spent.placed != 0 || spent.skipped != 0 {
		t.Fatalf("解码预算用尽应停止本轮：processed=%d placed=%d skipped=%d", spent.processed, spent.placed, spent.skipped)
	}
}

// 解码判定不完整的文件要计失败；同大小同修改时间的下一次直接命中缓存跳过，不再重跑解码。
func TestAutoIngestIntegrityGateCachesBadResult(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "bad.wav")
	if err := writeTestWAV(src, 1); err != nil {
		t.Fatal(err)
	}
	item := organize.Item{Src: src, Dst: filepath.Join(dir, "lib", "bad.wav"), DstDir: filepath.Join(dir, "lib")}

	// ffmpegPath 为空：解码必然失败，走「判定不完整」这条分支。
	r := &autoIngestRun{verifyIntegrity: true}
	if ok, stop := r.integrityGate(item); ok || stop {
		t.Fatalf("判定不完整时不应放行也不应停止：ok=%v stop=%v", ok, stop)
	}
	if r.failed != 1 || r.skipped != 0 || r.integrityChecks != 1 {
		t.Fatalf("判定不完整应计失败：failed=%d skipped=%d checks=%d", r.failed, r.skipped, r.integrityChecks)
	}

	if ok, stop := r.integrityGate(item); ok || stop {
		t.Fatalf("命中失败缓存时同样不动：ok=%v stop=%v", ok, stop)
	}
	if r.failed != 1 || r.skipped != 1 || r.integrityChecks != 1 {
		t.Fatalf("命中缓存不应重复解码也不应重复计失败：failed=%d skipped=%d checks=%d", r.failed, r.skipped, r.integrityChecks)
	}
}

// 落位过的目录必须进补扫队列，否则自动入库只是账本上多了几行、曲库里看不到。
func TestAutoIngestRequestRescanEnqueuesDirs(t *testing.T) {
	r := &autoIngestRun{}
	r.requestRescan()
	if dirs := takeRescanDirs(); len(dirs) != 0 {
		t.Fatalf("没有落位目录时不应登记任何路径：%v", dirs)
	}

	a := filepath.Join(t.TempDir(), "aa")
	b := filepath.Join(t.TempDir(), "bb")
	r.rescanDirs = map[string]bool{a: true, b: true}
	r.requestRescan()
	dirs := takeRescanDirs()
	got := map[string]bool{}
	for _, d := range dirs {
		got[d] = true
	}
	if len(dirs) != 2 || !got[filepath.Clean(a)] || !got[filepath.Clean(b)] {
		t.Fatalf("补扫目录应去重后全部登记：%v", dirs)
	}
}

// 一轮里「没静置够的跳过、正常的落位」要同时发生，计数与落位互不影响。
func TestAutoIngestCollectLoopPlacesWithinBudget(t *testing.T) {
	root := t.TempDir()
	inbox := filepath.Join(root, "inbox")
	if err := os.MkdirAll(inbox, 0o755); err != nil {
		t.Fatal(err)
	}
	mk := func(name string, age time.Duration) organize.Item {
		src := filepath.Join(inbox, name)
		if err := writeTestWAV(src, 1); err != nil {
			t.Fatal(err)
		}
		at := time.Now().Add(-age)
		if err := os.Chtimes(src, at, at); err != nil {
			t.Fatal(err)
		}
		return organize.Item{
			Src:     src,
			DstDir:  filepath.Join(root, "lib"),
			Dst:     filepath.Join(root, "lib", name),
			DstName: name,
		}
	}
	tooNew := mk("fresh.wav", 0)
	ready := mk("ready.wav", time.Hour)

	led, err := intake.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	r := &autoIngestRun{
		res:   &organize.CollectResult{Root: root, Items: []organize.Item{tooNew, ready}},
		led:   led,
		delay: time.Minute,
	}
	r.collectLoop()
	if r.placed != 1 || r.processed != 1 || r.skipped != 1 {
		t.Fatalf("应跳过未静置的一条、落位正常的一条：placed=%d processed=%d skipped=%d failed=%d",
			r.placed, r.processed, r.skipped, r.failed)
	}
	if _, err := os.Stat(tooNew.Src); err != nil {
		t.Fatal("未静置的文件不能被搬走")
	}
	if _, err := os.Stat(ready.Dst); err != nil {
		t.Fatalf("正常文件应已落位：%v", err)
	}
}

// 用户主动撤销与被新入库覆盖作废必须分开：前者是用户决定，后者只是旧记录失效，
// 两者都抑制未变化旧源的自动重放，但不能混在同一个集合里。
func TestAutoIngestRevertedAndSupersededAreSeparate(t *testing.T) {
	led, err := intake.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	userReverted := filepath.Join(t.TempDir(), "inbox", "user.flac")
	supersededSrc := filepath.Join(t.TempDir(), "inbox", "old.flac")
	placedSrc := filepath.Join(t.TempDir(), "inbox", "placed.flac")
	scannedSrc := filepath.Join(t.TempDir(), "inbox", "scanned.flac")
	unknownSrc := filepath.Join(t.TempDir(), "inbox", "unknown.flac")
	if _, err := led.Add(intake.Entry{Source: intake.SourceInbox, Src: userReverted, Dst: "d1", Status: intake.StatusReverted, At: 150}); err != nil {
		t.Fatal(err)
	}
	if _, err := led.Add(intake.Entry{Source: intake.SourceAuto, Src: supersededSrc, Dst: "d2", Status: intake.StatusSuperseded, At: 250}); err != nil {
		t.Fatal(err)
	}
	if _, err := led.Add(intake.Entry{Source: intake.SourceAuto, Src: placedSrc, Dst: "d3", Status: intake.StatusPlaced, At: 300}); err != nil {
		t.Fatal(err)
	}
	if _, err := led.Add(intake.Entry{Source: intake.SourceAuto, Src: scannedSrc, Dst: "d4", Status: intake.StatusScanned, At: 350}); err != nil {
		t.Fatal(err)
	}
	if _, err := led.Add(intake.Entry{Source: intake.SourceAuto, Src: unknownSrc, Dst: "d5", Status: intake.StatusUnknown, At: 360}); err != nil {
		t.Fatal(err)
	}
	reverted := autoIngestReverted(led)
	if _, ok := reverted[intake.SourceKey(userReverted)]; !ok || reverted[intake.SourceKey(userReverted)].At != 150 {
		t.Fatalf("撤销集合只能包含用户撤销记录：%v", reverted)
	}
	superseded := autoIngestSuperseded(led)
	if _, ok := superseded[intake.SourceKey(supersededSrc)]; !ok || superseded[intake.SourceKey(supersededSrc)].At != 250 {
		t.Fatalf("作废集合只能包含被覆盖作废记录：%v", superseded)
	}
	handled := autoIngestHandled(led)
	if len(handled) != 2 ||
		handled[intake.SourceKey(placedSrc)].At != 300 ||
		handled[intake.SourceKey(scannedSrc)].At != 350 {
		t.Fatalf("已入库集合只应包含 placed/scanned 源：%v", handled)
	}
}

// 被覆盖作废的旧源若还留在待整理目录且未变化，accept 必须跳过，不能下一轮
// 再把新文件覆盖回去（overwrite=always + delete_source=false）。
func TestAutoIngestOverwriteSupersededSourceNotReplayed(t *testing.T) {
	root := t.TempDir()
	srcOld := filepath.Join(root, "inbox", "old.wav")
	srcNew := filepath.Join(root, "inbox", "new.wav")
	if err := os.MkdirAll(filepath.Dir(srcOld), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := writeTestWAV(srcOld, 1); err != nil {
		t.Fatal(err)
	}
	if err := writeTestWAV(srcNew, 1); err != nil {
		t.Fatal(err)
	}
	oldTime := time.Now().Add(-10 * time.Minute)
	for _, p := range []string{srcOld, srcNew} {
		if err := os.Chtimes(p, oldTime, oldTime); err != nil {
			t.Fatal(err)
		}
	}
	dstDir := filepath.Join(root, "lib", "歌手", "专辑")
	dst := filepath.Join(dstDir, "same.wav")
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	led, err := intake.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	oldRecord, err := led.Add(intake.Entry{Source: intake.SourceAuto, Src: srcOld, Dst: dst, Status: intake.StatusPlaced})
	if err != nil {
		t.Fatal(err)
	}
	r := &autoIngestRun{led: led, res: &organize.CollectResult{Root: root}, deleteSource: false}
	r.placeOne(organize.Item{
		Src: srcNew, DstDir: dstDir, Dst: dst, DstName: "same.wav",
		Conflict: "exists", Verdict: "replace",
	})
	if r.placed != 1 || r.failed != 0 {
		t.Fatalf("覆盖落位应成功：placed=%d failed=%d 原因=%q", r.placed, r.failed, r.firstFail)
	}
	if e, _ := led.FindByID(oldRecord.ID); e.Status != intake.StatusSuperseded {
		t.Fatalf("旧记录应标记为被覆盖作废而非用户撤销：%+v", e)
	}
	// 模拟下一轮自动入库：旧源未变化，必须跳过，不能重新覆盖回去。
	next := &autoIngestRun{
		delay:      time.Minute,
		reverted:   autoIngestReverted(led),
		superseded: autoIngestSuperseded(led),
	}
	oldItem := organize.Item{
		Src: srcOld, DstDir: dstDir, Dst: dst, DstName: "same.wav",
		Conflict: "exists", Verdict: "replace",
	}
	if _, ok := next.superseded[intake.SourceKey(srcOld)]; !ok {
		t.Fatalf("作废旧源应进入抑制集合：%v", next.superseded)
	}
	if next.accept(oldItem) || next.skipped != 1 {
		t.Fatalf("未变化的作废旧源应被跳过：skipped=%d", next.skipped)
	}
}

// delete_source=false 时源文件留在待整理目录：已成功落位且未变化的源下一轮
// 不能再自动落位/覆盖并重复通知；源文件更新后才允许重新入库。
func TestAutoIngestUnchangedPlacedSourceNotReplayed(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "inbox", "same.wav")
	if err := os.MkdirAll(filepath.Dir(src), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := writeTestWAV(src, 1); err != nil {
		t.Fatal(err)
	}
	oldTime := time.Now().Add(-10 * time.Minute)
	if err := os.Chtimes(src, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	dstDir := filepath.Join(root, "lib", "歌手", "专辑")
	dst := filepath.Join(dstDir, "same.wav")
	item := organize.Item{Src: src, DstDir: dstDir, Dst: dst, DstName: "same.wav"}
	led, err := intake.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	r := &autoIngestRun{led: led, res: &organize.CollectResult{Root: root}, deleteSource: false}
	r.placeOne(item)
	if r.placed != 1 || r.failed != 0 {
		t.Fatalf("首轮落位应成功：placed=%d failed=%d 原因=%q", r.placed, r.failed, r.firstFail)
	}
	if _, err := os.Stat(src); err != nil {
		t.Fatalf("delete_source=false 时源应保留：%v", err)
	}

	// 模拟下一轮：目标已存在会被规划成 exists/replace，源未变化必须被抑制。
	replayed := item
	replayed.Conflict = "exists"
	replayed.Verdict = "replace"
	handled := autoIngestHandled(led)
	if at, ok := handled[intake.SourceKey(src)]; !ok || at.At == 0 || at.Size <= 0 || at.MTime == 0 {
		t.Fatalf("首轮 placed 源应进入已入库集合并保留文件指纹：%v", handled)
	}
	next := &autoIngestRun{
		res:     &organize.CollectResult{Root: root, Items: []organize.Item{replayed}},
		led:     led,
		delay:   time.Minute,
		handled: handled,
	}
	next.collectLoop()
	if next.placed != 0 || next.skipped != 1 || next.processed != 0 {
		t.Fatalf("未变化的已入库源应被跳过：placed=%d skipped=%d processed=%d", next.placed, next.skipped, next.processed)
	}

	// 用户后来更新/替换了同名源文件：不能永久拦住。
	if err := writeTestWAV(src, 2); err != nil {
		t.Fatal(err)
	}
	freshTime := time.Now().Add(3 * time.Second)
	if err := os.Chtimes(src, freshTime, freshTime); err != nil {
		t.Fatal(err)
	}
	fresh := &autoIngestRun{delay: 0, handled: autoIngestHandled(led)}
	if !fresh.accept(replayed) {
		t.Fatal("更新后的同名源应允许重新自动入库")
	}
}

// delete_source=false 时已入库源不能占满 DefaultLimit 把新文件永久饿死：
// 账本抑制表必须在 Collect 截断前参与过滤，第 501 个新文件仍要进入本轮规划。
func TestAutoIngestFiltersHandledSourcesBeforeLimit(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()

	inbox := t.TempDir()
	root := t.TempDir()
	handled := map[string]intake.SourceStamp{}
	future := time.Now().Add(time.Hour).Unix()
	for i := 0; i < organize.DefaultLimit; i++ {
		p := filepath.Join(inbox, fmt.Sprintf("a%04d.mp3", i))
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		handled[intake.SourceKey(p)] = intake.SourceStamp{At: future}
	}
	fresh := filepath.Join(inbox, "z-fresh.mp3")
	if err := os.WriteFile(fresh, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := &autoIngestRun{
		org:     organize.ConfigFromSnapshot(store.ConfigFromObj(map[string]any{"organize": map[string]any{"inbox": inbox, "root": root}})),
		handled: handled,
	}
	if !r.collect() {
		t.Fatal("collect 不应失败")
	}
	if r.res == nil || len(r.res.Items) != 1 || filepath.Clean(r.res.Items[0].Src) != filepath.Clean(fresh) {
		t.Fatalf("已处理源应在 limit 前被过滤，只规划新文件 %s，实际 res=%+v", fresh, r.res)
	}
}

func TestAutoIngestPlacedNoteKeepsLeaseWarningInLedger(t *testing.T) {
	plain := organize.Outcome{Status: organize.ExecPlaced}
	note, parts := autoIngestPlacedNote(plain)
	if note != "自动入库" || len(parts) != 1 || parts[0].Code != "intake_note_auto" {
		t.Fatalf("普通落位备注应保持原样：note=%q parts=%+v", note, parts)
	}
	out := organize.Outcome{Status: organize.ExecPlaced}
	out.AddNote("manual_write_lease_expired", "音频已落位，但写入排队超时，源文件未删除", nil)
	note, parts = autoIngestPlacedNote(out)
	if !strings.Contains(note, "源文件未删除") || len(parts) != 2 || parts[1].Code != "manual_write_lease_expired" {
		t.Fatalf("落位后的租约提示应写入账本：note=%q parts=%+v", note, parts)
	}
}
