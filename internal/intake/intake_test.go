package intake

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// 改名之后账本必须跟着走：否则撤销指向一个不存在的文件。
func TestRelocateFollowsRename(t *testing.T) {
	dir := t.TempDir()
	led, err := Open(dir)
	if err != nil {
		t.Fatalf("打开账本失败：%v", err)
	}
	oldPath := filepath.Join("music", "未知专辑", "某首.flac")
	newPath := filepath.Join("music", "正确专辑", "某首.flac")
	if _, err := led.Add(Entry{Source: SourceInbox, Src: oldPath, Dst: oldPath, Size: 100}); err != nil {
		t.Fatalf("写入记录失败：%v", err)
	}

	if hit, rerr := led.RelocateChecked(oldPath, newPath); !hit || rerr != nil {
		t.Fatalf("改名之后应命中账本且落盘成功：hit=%v err=%v", hit, rerr)
	}
	if e, ok := led.FindByDst(newPath); !ok {
		t.Fatal("账本没有改到新路径")
	} else if e.Dst == oldPath {
		t.Fatal("账本仍指向旧路径")
	}

	// 落盘要真的写进去，重启进程后不能丢。
	reopened, err := Open(dir)
	if err != nil {
		t.Fatalf("重新打开账本失败：%v", err)
	}
	if _, ok := reopened.FindByDst(newPath); !ok {
		t.Fatal("重新加载后新路径不存在，改名没有落盘")
	}
	if _, ok := reopened.FindByDst(oldPath); ok {
		t.Fatal("重新加载后旧路径仍然存在")
	}
}

func TestRelocateIgnoresUnrelated(t *testing.T) {
	led, err := Open(t.TempDir())
	if err != nil {
		t.Fatalf("打开账本失败：%v", err)
	}
	if hit, rerr := led.RelocateChecked(filepath.Join("music", "没记录过.flac"), filepath.Join("music", "新.flac")); hit || rerr != nil {
		t.Fatalf("账本里没有这个文件，不该命中：hit=%v err=%v", hit, rerr)
	}
	if hit, rerr := led.RelocateChecked("", "music"); hit || rerr != nil {
		t.Fatalf("空路径不该命中：hit=%v err=%v", hit, rerr)
	}
	same := filepath.Join("music", "同名.flac")
	if _, err := led.Add(Entry{Src: same, Dst: same}); err != nil {
		t.Fatalf("写入记录失败：%v", err)
	}
	if hit, rerr := led.RelocateChecked(same, same); hit || rerr != nil {
		t.Fatalf("新旧路径相同时不该改动：hit=%v err=%v", hit, rerr)
	}
	// 已撤销的记录已经退出活跃集合，改名不该再动它。
	if _, serr := led.UpdateChecked(led.List(1, "", "")[0].ID, StatusReverted, ""); serr != nil {
		t.Fatal(serr)
	}
	if hit, rerr := led.RelocateChecked(same, filepath.Join("music", "别的.flac")); hit || rerr != nil {
		t.Fatalf("已撤销的记录不该再被改名同步：hit=%v err=%v", hit, rerr)
	}
}

// 数据目录变了（测试切临时目录、部署目录迁移）必须重建单例：否则展示与撤销
// 继续读写旧目录下的 intake.json，用户在「最近入库」里看到的是过期内容。
func TestDefaultFollowsDataDirChange(t *testing.T) {
	d1, d2 := t.TempDir(), t.TempDir()
	t.Setenv("TRIM_PKGVAR", d1)
	store.InitPaths()
	if _, err := Default(); err != nil {
		t.Fatalf("第一个数据目录下打开账本失败：%v", err)
	}

	t.Setenv("TRIM_PKGVAR", d2)
	store.InitPaths()
	led, err := Default()
	if err != nil {
		t.Fatalf("切换数据目录后打开账本失败：%v", err)
	}
	if _, err := led.Add(Entry{Source: SourceManual, Src: "a.flac", Dst: "a.flac"}); err != nil {
		t.Fatalf("写入记录失败：%v", err)
	}
	// 写盘必须落在新目录，而不是旧实例还指着的 d1。
	if _, err := os.Stat(filepath.Join(d2, "intake.json")); err != nil {
		t.Fatalf("账本没有写进新数据目录：%v", err)
	}
}

// 回归：账本落盘失败必须能被调用方看见（撤销/改名后重启状态复活）。
func TestCheckedUpdateReportsSaveError(t *testing.T) {
	dir := t.TempDir()
	led, err := Open(dir)
	if err != nil {
		t.Fatalf("打开账本失败：%v", err)
	}
	e, err := led.Add(Entry{Source: SourceInbox, Src: "a.flac", Dst: "b.flac", Size: 1})
	if err != nil {
		t.Fatalf("写入记录失败：%v", err)
	}
	// 把账本目录位置占成一个普通文件：建目录必然失败，落盘也就失败。
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	hit, serr := led.UpdateChecked(e.ID, StatusReverted, "x")
	if !hit {
		t.Fatal("记录存在时 UpdateChecked 应命中")
	}
	if serr == nil {
		t.Fatal("落盘失败必须返回错误，不能吞掉")
	}
	if _, serr := led.RelocateChecked("none", "none2"); serr != nil {
		t.Fatalf("未命中时不应报错：%v", serr)
	}
}

// 「最近入库」待确认队列：只收自动整理产生、还没确认、还在库里的记录。
func TestQueueOnlyAutoUnreviewedInLibrary(t *testing.T) {
	dir := t.TempDir()
	led, err := Open(dir)
	if err != nil {
		t.Fatalf("打开账本失败：%v", err)
	}
	auto := Entry{Source: SourceInbox, Src: "in/a.flac", Dst: "lib/a.flac", JobID: "j1"}
	if _, err := led.Add(auto); err != nil {
		t.Fatal(err)
	}
	// 手动入库（没有 JobID）
	if _, err := led.Add(Entry{Source: SourceInbox, Src: "in/b.flac", Dst: "lib/b.flac", Note: "手动入库"}); err != nil {
		t.Fatal(err)
	}
	// 自动整理但已确认
	okEntry := Entry{Source: SourceInbox, Src: "in/c.flac", Dst: "lib/c.flac", JobID: "j1", Review: ReviewOK}
	if _, err := led.Add(okEntry); err != nil {
		t.Fatal(err)
	}
	// 自动整理但已撤销：文件不在库里，不该再占队列
	if _, err := led.Add(Entry{Source: SourceInbox, Src: "in/d.flac", Dst: "lib/d.flac", JobID: "j1", Status: StatusReverted}); err != nil {
		t.Fatal(err)
	}
	q := led.Queue(0)
	if len(q) != 1 || q[0].Src != "in/a.flac" {
		t.Fatalf("队列应只剩自动整理那条，实际 %+v", q)
	}
	if got := led.Queue(1); len(got) != 1 {
		t.Fatalf("limit 生效后仍应是 1 条，实际 %d", len(got))
	}
}

// 确认标记与改路径都要落盘：否则重启后队列又满、撤销又指向旧路径。
func TestMarkReviewAndRepathedPersist(t *testing.T) {
	dir := t.TempDir()
	led, err := Open(dir)
	if err != nil {
		t.Fatalf("打开账本失败：%v", err)
	}
	e, err := led.Add(Entry{
		Source: SourceInbox, Src: "in/a.flac", Dst: "lib/x/a.flac", JobID: "j1",
		Sidecars: []string{"lib/x/a.lrc", "lib/x/cover.jpg"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if hit, serr := led.MarkReview(e.ID, ReviewOK); !hit || serr != nil {
		t.Fatalf("标记确认应命中且不报错：hit=%v err=%v", hit, serr)
	}
	if len(led.Queue(0)) != 0 {
		t.Fatal("已确认的记录不应再出现在队列里")
	}
	if hit, serr := led.MarkReview(e.ID, ReviewPending); !hit || serr != nil {
		t.Fatalf("取消确认应命中且不报错：hit=%v err=%v", hit, serr)
	}
	if len(led.Queue(0)) != 1 {
		t.Fatal("取消确认后应回到队列")
	}

	if hit, serr := led.RepathedParts(e.ID, "lib/y/a.flac", []string{"lib/y/a.lrc"}, "路径已改：a.flac", nil); !hit || serr != nil {
		t.Fatalf("改路径应命中且不报错：hit=%v err=%v", hit, serr)
	}
	// 重新打开验证落盘
	led2, err := Open(dir)
	if err != nil {
		t.Fatalf("重开账本失败：%v", err)
	}
	got, ok := led2.FindByID(e.ID)
	if !ok {
		t.Fatal("重开后找不到记录")
	}
	if got.Dst != "lib/y/a.flac" || len(got.Sidecars) != 1 || got.Sidecars[0] != "lib/y/a.lrc" {
		t.Fatalf("新路径/随行文件没有持久化：%+v", got)
	}
	if got.Review != ReviewPending || got.Src != "in/a.flac" {
		t.Fatalf("确认标记或源路径被意外改动：%+v", got)
	}
	// 已撤销的记录不能再改路径/确认：文件已经退回原处了。
	if _, serr := led.UpdateChecked(e.ID, StatusReverted, "撤销"); serr != nil {
		t.Fatal(serr)
	}
	if hit, _ := led.RepathedParts(e.ID, "lib/z/a.flac", nil, "", nil); hit {
		t.Fatal("已撤销的记录不应再被改路径")
	}
	if hit, _ := led.MarkReview(e.ID, ReviewOK); hit {
		t.Fatal("已撤销的记录不应再被确认")
	}
}

// 同一旧路径上的多条存活记录必须一起改：只改第一条会让第二条继续指向旧文件。
func TestRelocateUpdatesAllMatchingEntries(t *testing.T) {
	dir := t.TempDir()
	led, err := Open(dir)
	if err != nil {
		t.Fatalf("打开账本失败：%v", err)
	}
	oldPath := filepath.Join("music", "旧目录", "某首.flac")
	newPath := filepath.Join("music", "新目录", "某首.flac")
	for i := 0; i < 2; i++ {
		if _, err := led.Add(Entry{Source: SourceInbox, Src: oldPath, Dst: oldPath, Size: 100}); err != nil {
			t.Fatalf("写入记录失败：%v", err)
		}
	}
	if hit, rerr := led.RelocateChecked(oldPath, newPath); !hit || rerr != nil {
		t.Fatalf("应命中并落盘：hit=%v err=%v", hit, rerr)
	}
	for _, e := range led.List(10, "", "") {
		if e.Status != StatusPlaced && e.Status != StatusScanned {
			continue
		}
		if filepath.Clean(e.Dst) != newPath {
			t.Fatalf("记录仍指向旧路径：%s", e.Dst)
		}
	}
	reopened, err := Open(dir)
	if err != nil {
		t.Fatalf("重新打开账本失败：%v", err)
	}
	if _, ok := reopened.FindByDst(oldPath); ok {
		t.Fatal("重新加载后仍有记录指向旧路径")
	}
}

func TestAddManyPersistsBatch(t *testing.T) {
	dir := t.TempDir()
	l, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	out, err := l.AddMany([]Entry{
		{Source: SourceManual, Src: "a", Dst: "a", Status: StatusScanned},
		{Source: SourceManual, Src: "b", Dst: "b", Status: StatusScanned},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 2 || out[0].ID == "" || out[1].ID == "" {
		t.Fatalf("批量记录应生成 ID：%#v", out)
	}
	reopened, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := len(reopened.List(0, "", "")); got != 2 {
		t.Fatalf("批量记录应一次落盘 2 条，实际 %d", got)
	}
}

// 覆盖入库后作废同 Dst 的旧活跃记录：placed/scanned 都失效，新记录与其它路径
// 的记录不受影响，结果落盘后重新打开仍然有效。
func TestVoidOverwrittenKeepsNewestAndOtherPaths(t *testing.T) {
	dir := t.TempDir()
	led, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(t.TempDir(), "lib", "song.mp3")
	other := filepath.Join(t.TempDir(), "lib", "other.mp3")
	oldPlaced, err := led.Add(Entry{Source: SourceInbox, Src: "s1", Dst: dst, Status: StatusPlaced})
	if err != nil {
		t.Fatal(err)
	}
	oldScanned, err := led.Add(Entry{Source: SourceAuto, Src: "s2", Dst: dst, Status: StatusScanned})
	if err != nil {
		t.Fatal(err)
	}
	oldReverted, err := led.Add(Entry{Source: SourceAuto, Src: "s3", Dst: dst, Status: StatusReverted, Note: "已撤销"})
	if err != nil {
		t.Fatal(err)
	}
	keepOther, err := led.Add(Entry{Source: SourceManual, Src: "x", Dst: other, Status: StatusPlaced})
	if err != nil {
		t.Fatal(err)
	}
	newest, err := led.Add(Entry{Source: SourceInbox, Src: "new", Dst: dst, Status: StatusPlaced})
	if err != nil {
		t.Fatal(err)
	}
	n, err := led.VoidOverwritten(dst, newest.ID)
	if err != nil || n != 2 {
		t.Fatalf("应作废 2 条旧记录：n=%d err=%v", n, err)
	}
	for _, id := range []string{oldPlaced.ID, oldScanned.ID} {
		e, ok := led.FindByID(id)
		if !ok || e.Status != StatusSuperseded || len(e.NoteParts) != 1 || e.NoteParts[0].Code != "intake_note_void_overwritten" {
			t.Fatalf("旧记录 %s 应作废并带备注：%+v", id, e)
		}
	}
	if e, _ := led.FindByID(newest.ID); e.Status != StatusPlaced {
		t.Fatalf("新记录不应被作废：%+v", e)
	}
	if e, _ := led.FindByID(keepOther.ID); e.Status != StatusPlaced {
		t.Fatalf("其它路径的记录不应受影响：%+v", e)
	}
	if e, _ := led.FindByID(oldReverted.ID); e.Status != StatusReverted || e.Note != "已撤销" {
		t.Fatalf("已撤销的旧记录不应被改写：%+v", e)
	}
	// 无命中不报错、不改状态。
	if n, err := led.VoidOverwritten(dst, newest.ID); err != nil || n != 0 {
		t.Fatalf("重复调用应无命中：n=%d err=%v", n, err)
	}
	reopened, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if e, ok := reopened.FindByID(oldPlaced.ID); !ok || e.Status != StatusSuperseded {
		t.Fatalf("作废结果应落盘：%+v", e)
	}
}

// 落盘失败时内存条目必须降级为待核对：否则任务按「待核对」收尾，但下一次
// 成功保存会把它们当 placed 持久化，状态与结论漂移。
func TestAddManySaveFailureMarksUnknownAndLaterPersistsUnknown(t *testing.T) {
	dir := t.TempDir()
	led, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := led.AddMany([]Entry{
		{Source: SourceInbox, Src: "s1", Dst: "d1", Status: StatusPlaced},
		{Source: SourceInbox, Src: "s2", Dst: "d2", Status: StatusPlaced},
	})
	if err == nil {
		t.Fatal("账本不可写时必须返回错误")
	}
	if len(out) != 2 || out[0].Status != StatusUnknown || out[1].Status != StatusUnknown {
		t.Fatalf("写盘失败的批量记录应降级为 unknown：%+v", out)
	}
	inMem := led.List(0, "", "")
	if len(inMem) != 2 || inMem[0].Status != StatusUnknown || inMem[1].Status != StatusUnknown {
		t.Fatalf("内存条目也应保留并标为 unknown：%+v", inMem)
	}
	if !strings.Contains(out[0].Note, "账本写盘失败") {
		t.Fatalf("应保留写盘失败原因：%q", out[0].Note)
	}
	// 恢复可写后任意一次成功保存，都不能把失败批次复活成 placed。
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := led.Add(Entry{Source: SourceManual, Src: "ok", Dst: "ok", Status: StatusPlaced}); err != nil {
		t.Fatalf("恢复可写后保存应成功：%v", err)
	}
	reopened, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	saved := reopened.List(0, SourceInbox, "")
	if len(saved) != 2 || saved[0].Status != StatusUnknown || saved[1].Status != StatusUnknown {
		t.Fatalf("失败批次重新打开后仍应是 unknown，不能变成 placed：%+v", saved)
	}
}

// 单条 Add 落盘失败同理：返回的条目与内存视图都降级为未知。
func TestAddSaveFailureMarksUnknown(t *testing.T) {
	dir := t.TempDir()
	led, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	e, err := led.Add(Entry{
		Source: SourceAuto, Src: "s", Dst: "d", Status: StatusPlaced,
		Note:      "自动入库",
		NoteParts: []NotePart{{Text: "自动入库", Code: "intake_note_auto"}},
	})
	if err == nil {
		t.Fatal("账本不可写时必须返回错误")
	}
	if e.Status != StatusUnknown {
		t.Fatalf("返回条目应降级为 unknown：%+v", e)
	}
	if got, ok := led.FindByID(e.ID); !ok || got.Status != StatusUnknown {
		t.Fatalf("内存条目应降级为 unknown：%+v", got)
	}
	if len(e.NoteParts) != 2 || e.NoteParts[0].Code != "intake_note_auto" ||
		e.NoteParts[1].Code != "intake_note_save_failed" || !strings.Contains(e.NoteParts[1].Text, "账本写盘失败") {
		t.Fatalf("结构化备注应保留原片段并追加写盘失败原因：%+v", e.NoteParts)
	}
	if !strings.Contains(e.Note, "自动入库") || !strings.Contains(e.Note, "账本写盘失败") {
		t.Fatalf("中文备注应保留原内容并追加失败原因：%q", e.Note)
	}
}

// 手动改路径要保留原来的业务备注与结构化片段；重复改路径只保留最新一条路径说明。
func TestRelocateCheckedPreservesPriorNotes(t *testing.T) {
	led, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	oldPath := filepath.Join("music", "旧目录", "a.flac")
	first, err := led.Add(Entry{
		Source: SourceAuto, Src: "inbox/a.flac", Dst: oldPath, Status: StatusPlaced,
		Note:      "自动入库",
		NoteParts: []NotePart{{Text: "自动入库", Code: "intake_note_auto"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	mid := filepath.Join("music", "中目录", "a.flac")
	last := filepath.Join("music", "新目录", "a.flac")
	if hit, err := led.RelocateChecked(oldPath, mid); !hit || err != nil {
		t.Fatalf("第一次改路径失败：%v %v", hit, err)
	}
	if hit, err := led.RelocateChecked(mid, last); !hit || err != nil {
		t.Fatalf("第二次改路径失败：%v %v", hit, err)
	}
	e, ok := led.FindByID(first.ID)
	if !ok {
		t.Fatal("记录丢失")
	}
	if e.Dst != last {
		t.Fatalf("路径未更新：%q", e.Dst)
	}
	if len(e.NoteParts) != 2 || e.NoteParts[0].Code != "intake_note_auto" ||
		e.NoteParts[1].Code != "intake_note_relocated" || e.NoteParts[1].Params["name"] != "a.flac" {
		t.Fatalf("应保留原备注片段并只保留最新一条路径说明：%+v", e.NoteParts)
	}
	if !strings.Contains(e.Note, "自动入库") || !strings.Contains(e.Note, "路径已更新：a.flac") {
		t.Fatalf("中文备注应保留原始内容并追加路径说明：%q", e.Note)
	}
	if strings.Count(e.Note, "路径已更新") != 1 {
		t.Fatalf("重复改路径不应累积旧路径说明：%q", e.Note)
	}
}

// 旧账本里把覆盖作废写成 reverted 的记录，读入时应懒迁移为 superseded，
// 真正用户撤销的 reverted 保持不变；后续保存落盘后再次打开仍正确。
func TestLegacyVoidedRevertedEntriesLoadAsSuperseded(t *testing.T) {
	dir := t.TempDir()
	legacy := struct {
		Entries []Entry `json:"entries"`
	}{
		Entries: []Entry{
			{
				ID: "voided", At: 100, Source: SourceAuto, Src: "inbox/old.flac", Dst: "lib/old.flac",
				Status: StatusReverted, Note: "目标路径被新的入库覆盖，原记录作废（避免撤销搬错文件）",
				NoteParts: []NotePart{{Text: "目标路径被新的入库覆盖，原记录作废（避免撤销搬错文件）", Code: noteCodeVoidOverwritten}},
			},
			{
				ID: "user", At: 200, Source: SourceInbox, Src: "inbox/user.flac", Dst: "lib/user.flac",
				Status: StatusReverted, Note: "已撤销",
				NoteParts: []NotePart{{Text: "已撤销", Code: "intake_note_reverted"}},
			},
		},
	}
	raw, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "intake.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	led, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if e, ok := led.FindByID("voided"); !ok || e.Status != StatusSuperseded || e.At != 100 {
		t.Fatalf("旧版作废记录应迁移为 superseded 且保留时间：%+v", e)
	}
	if e, ok := led.FindByID("user"); !ok || e.Status != StatusReverted {
		t.Fatalf("用户撤销记录不应被迁移：%+v", e)
	}
	if _, err := led.Add(Entry{Source: SourceManual, Src: "new", Dst: "new", Status: StatusPlaced}); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if e, ok := reopened.FindByID("voided"); !ok || e.Status != StatusSuperseded {
		t.Fatalf("迁移结果应在下次保存后落盘：%+v", e)
	}
}

// 业务备注正文里本来就有「路径已更新：」时不能被截断；只有末尾追加的
// 路径说明才应被替换。
func TestRelocatePreservesBusinessNoteContainingPhrase(t *testing.T) {
	led, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	oldPath := filepath.Join("music", "旧目录", "a.flac")
	newPath := filepath.Join("music", "新目录", "a.flac")
	original := "说明路径已更新：请复查"
	first, err := led.Add(Entry{Source: SourceManual, Src: oldPath, Dst: oldPath, Status: StatusPlaced, Note: original})
	if err != nil {
		t.Fatal(err)
	}
	if hit, err := led.RelocateChecked(oldPath, newPath); !hit || err != nil {
		t.Fatalf("改路径失败：%v %v", hit, err)
	}
	e, ok := led.FindByID(first.ID)
	if !ok {
		t.Fatal("记录丢失")
	}
	if !strings.Contains(e.Note, original) || !strings.HasSuffix(e.Note, "路径已更新：a.flac") {
		t.Fatalf("业务备注正文不应被当作旧路径说明截断：%q", e.Note)
	}
}

// 文件名包含中文分号时，多次改路径也不能让旧路径说明累积。
func TestRelocateWithSemicolonNameDoesNotAccumulate(t *testing.T) {
	led, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	firstPath := filepath.Join("music", "旧目录", "a；b.flac")
	secondPath := filepath.Join("music", "中目录", "a；b.flac")
	lastPath := filepath.Join("music", "新目录", "a；b.flac")
	first, err := led.Add(Entry{
		Source: SourceManual, Src: firstPath, Dst: firstPath, Status: StatusPlaced,
		Note: "手动入库", NoteParts: []NotePart{{Text: "手动入库", Code: "intake_note_manual"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if hit, err := led.RelocateChecked(firstPath, secondPath); !hit || err != nil {
		t.Fatalf("第一次改路径失败：%v %v", hit, err)
	}
	e, ok := led.FindByID(first.ID)
	if !ok {
		t.Fatal("记录丢失")
	}
	if want := "手动入库；路径已更新：a；b.flac"; e.Note != want {
		t.Fatalf("第一次改路径备注错误：%q，应为 %q", e.Note, want)
	}
	if hit, err := led.RelocateChecked(secondPath, lastPath); !hit || err != nil {
		t.Fatalf("第二次改路径失败：%v %v", hit, err)
	}
	e, ok = led.FindByID(first.ID)
	if !ok {
		t.Fatal("记录丢失")
	}
	if want := "手动入库；路径已更新：a；b.flac"; e.Note != want {
		t.Fatalf("重复改路径不应累积旧路径说明：%q，应为 %q", e.Note, want)
	}
	if len(e.NoteParts) != 2 || e.NoteParts[0].Code != "intake_note_manual" ||
		e.NoteParts[1].Code != "intake_note_relocated" || e.NoteParts[1].Params["name"] != "a；b.flac" {
		t.Fatalf("结构化备注应只保留最新一条路径说明：%+v", e.NoteParts)
	}
}

// 旧账本没有结构化备注片段时，按旧目标主文件名精确裁剪末尾路径段。
func TestRelocateLegacySemicolonSuffixWithoutParts(t *testing.T) {
	led, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	oldPath := filepath.Join("music", "旧目录", "a；b.flac")
	newPath := filepath.Join("music", "新目录", "a；b.flac")
	note := relocatedNotePrefix + filepath.Base(oldPath)
	first, err := led.Add(Entry{Source: SourceManual, Src: oldPath, Dst: oldPath, Status: StatusPlaced, Note: note})
	if err != nil {
		t.Fatal(err)
	}
	if hit, err := led.RelocateChecked(oldPath, newPath); !hit || err != nil {
		t.Fatalf("改路径失败：%v %v", hit, err)
	}
	e, ok := led.FindByID(first.ID)
	if !ok {
		t.Fatal("记录丢失")
	}
	if e.Note != relocatedNotePrefix+"a；b.flac" {
		t.Fatalf("旧备注里的路径段应按旧文件名精确替换：%q", e.Note)
	}
}

func TestRelocateSidecarCheckedFollowsLyricRename(t *testing.T) {
	dir := t.TempDir()
	led, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join("music", "专辑", "song.flac")
	oldLrc := filepath.Join("music", "专辑", "old.lrc")
	newLrc := filepath.Join("music", "专辑", "song.lrc")
	cover := filepath.Join("music", "专辑", "cover.jpg")
	e, err := led.Add(Entry{Source: SourceInbox, Src: "inbox/song.flac", Dst: dst, Sidecars: []string{oldLrc, cover}})
	if err != nil {
		t.Fatal(err)
	}
	if hit, err := led.RelocateSidecarChecked(oldLrc, newLrc); !hit || err != nil {
		t.Fatalf("歌词改名应同步账本：hit=%v err=%v", hit, err)
	}
	got, ok := led.FindByDst(dst)
	if !ok || len(got.Sidecars) != 2 || got.Sidecars[0] != newLrc || got.Sidecars[1] != cover {
		t.Fatalf("随行文件未同步：%+v", got.Sidecars)
	}
	reopened, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got2, ok := reopened.FindByID(e.ID); !ok || len(got2.Sidecars) != 2 || got2.Sidecars[0] != newLrc {
		t.Fatalf("改名未落盘：%+v", got2.Sidecars)
	}
	if hit, err := led.RelocateSidecarChecked(filepath.Join("music", "无关.lrc"), newLrc); hit || err != nil {
		t.Fatalf("无关歌词不该命中：hit=%v err=%v", hit, err)
	}
}

func TestMarkRevertedAdvancesAtAndPersists(t *testing.T) {
	dir := t.TempDir()
	led, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	e, err := led.Add(Entry{Source: SourceInbox, Src: "inbox/a.flac", Dst: "music/a.flac", At: 100})
	if err != nil {
		t.Fatal(err)
	}
	parts := []NotePart{{Text: "已退回待整理目录", Code: "intake_undo_audio"}}
	at := time.Now().Unix() + 60
	if hit, err := led.MarkReverted(e.ID, at, "撤销", parts); !hit || err != nil {
		t.Fatalf("标记撤销失败：hit=%v err=%v", hit, err)
	}
	got, ok := led.FindByID(e.ID)
	if !ok || got.Status != StatusReverted || got.At != at || len(got.NoteParts) != 1 {
		t.Fatalf("撤销记录字段不对：%+v", got)
	}
	reopened, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got2, ok := reopened.FindByID(e.ID); !ok || got2.Status != StatusReverted || got2.At != at {
		t.Fatalf("撤销时间未落盘：%+v", got2)
	}
}

func TestLedgerLoadRejectsEmptyShapesAndBacksUp(t *testing.T) {
	for name, raw := range map[string]string{
		"null":         "null",
		"empty object": "{}",
		"null entries": `{"entries":null}`,
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "intake.json"), []byte(raw), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := Open(dir); err != nil {
				t.Fatalf("打开损坏账本不应报错：%v", err)
			}
			backups, _ := filepath.Glob(filepath.Join(dir, "intake.json.corrupt-*"))
			if len(backups) == 0 {
				t.Fatalf("%s 应留存损坏备份", raw)
			}
		})
	}
}
