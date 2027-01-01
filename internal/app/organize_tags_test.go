package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/intake"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func TestOrganizeTagBatchValidation(t *testing.T) {
	if _, _, fail := New().Organize.TagBatchList(nil); fail == nil {
		t.Fatal("空 srcs 应失败")
	}
	if _, fail := New().Organize.TagBatchFrom(OrganizeTagBatchInput{}); fail == nil || fail.Code != "organize_tags_empty" {
		t.Fatalf("空标签应失败：%#v", fail)
	}
	if _, fail := organizeTagBatchCover("不是 base64"); fail == nil || fail.Code != "cover_invalid_base64" {
		t.Fatalf("非法封面应失败：%#v", fail)
	}
	if _, fail := organizeTagBatchCover("data:image/jpeg;base64,"); fail == nil || fail.Code != "cover_empty" {
		t.Fatalf("空封面应失败：%#v", fail)
	}
	if _, fail := New().Organize.ApplyTagBatch(context.Background(), "", nil, OrganizeTagBatch{Updates: map[string]string{"album": "x"}}); fail == nil || fail.Code != "organize_files_empty" {
		t.Fatalf("空文件列表应失败：%#v", fail)
	}
	inbox := t.TempDir()
	outside := t.TempDir()
	if fail := organizeTagBatchOne(inbox, filepath.Join(outside, "a.flac")); fail == nil || fail.Code != "batch_outside_unsorted" {
		t.Fatalf("目录外文件应失败：%#v", fail)
	}
	if fail := organizeTagBatchOne(inbox, filepath.Join(inbox, "missing.flac")); fail == nil || fail.Code != "file_not_regular" {
		t.Fatalf("不存在文件应失败：%#v", fail)
	}
}

func TestOrganizeTagBatchCover(t *testing.T) {
	raw := "data:image/jpeg;base64," + strings.Repeat("A", 16)
	if _, fail := organizeTagBatchCover(raw); fail == nil {
		t.Fatal("伪造图片应失败")
	}
}

func TestOrganizeTagBatchStopsWhenRequestCanceled(t *testing.T) {
	inbox := t.TempDir()
	var srcs []string
	for _, name := range []string{"01.mp3", "02.mp3"} {
		p := filepath.Join(inbox, name)
		if err := os.WriteFile(p, []byte("not really audio"), 0o600); err != nil {
			t.Fatal(err)
		}
		srcs = append(srcs, p)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	res, fail := New().Organize.ApplyTagBatch(ctx, inbox, srcs, OrganizeTagBatch{Updates: map[string]string{"album": "x"}})
	if fail != nil {
		t.Fatalf("取消不是校验错误：%#v", fail)
	}
	if !res.Canceled || res.Updated != 0 || res.Failed != 0 || res.Skipped != len(srcs) {
		t.Fatalf("请求取消后不应继续写盘且应统计未处理数：%#v", res)
	}
	for _, p := range srcs {
		raw, err := os.ReadFile(p)
		if err != nil || string(raw) != "not really audio" {
			t.Fatalf("取消后文件不应被改动：%s %q %v", p, raw, err)
		}
	}
}

func TestOrganizeTagBatchAliveAborts(t *testing.T) {
	inbox := t.TempDir()
	var srcs []string
	for _, name := range []string{"01.mp3", "02.mp3"} {
		p := filepath.Join(inbox, name)
		if err := os.WriteFile(p, []byte("not really audio"), 0o600); err != nil {
			t.Fatal(err)
		}
		srcs = append(srcs, p)
	}
	calls := 0
	res, fail := New().Organize.ApplyTagBatch(context.Background(), inbox, srcs, OrganizeTagBatch{Updates: map[string]string{"album": "x"}}, func() bool {
		calls++
		return calls <= len(srcs) // 校验阶段放行，进入写盘阶段前租约失效
	})
	if fail != nil {
		t.Fatalf("租约失效不是校验错误：%#v", fail)
	}
	if !res.Canceled || res.Updated != 0 || res.Skipped != len(srcs) || calls != len(srcs)+1 {
		t.Fatalf("租约失效后应中止并统计未处理数：%#v calls=%d", res, calls)
	}
}

func TestOrganizeTagLeaseExpiresAfterWrite(t *testing.T) {
	inbox := t.TempDir()
	src := filepath.Join(inbox, "a.flac")
	writeTestFLAC(t, src)
	calls := 0
	res, fail := New().Organize.ApplyTag(OrganizeTagCommand{
		Src: src, Inbox: inbox, Updates: map[string]string{"album": "x"},
		Alive: func() bool { calls++; return calls <= 2 },
	})
	if fail != nil || !res.Written || res.InLibrary || res.Partial {
		t.Fatalf("待整理文件标签已写完时租约过期应按成功返回：%+v fail=%+v", res, fail)
	}
}

func TestOrganizeTagLeaseExpiredBeforeWrite(t *testing.T) {
	inbox := t.TempDir()
	src := filepath.Join(inbox, "a.flac")
	writeTestFLAC(t, src)
	res, fail := New().Organize.ApplyTag(OrganizeTagCommand{
		Src: src, Inbox: inbox, Updates: map[string]string{"album": "x"},
		Alive: func() bool { return false },
	})
	if fail == nil || fail.Status != 409 || fail.Code != "manual_write_lease_expired" || res.Written {
		t.Fatalf("写盘前租约失效应返回 409 且标记未写入：%+v %+v", res, fail)
	}
}

// 库内曲目标签已写盘但租约在同步索引前失效：返回显式部分完成，不再用 409
// 把“已经写了一半”误报成完全没写；索引同步回调也不能再执行。
func TestOrganizeTagPartialWhenLeaseExpiresBeforeIndexSync(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	root := t.TempDir()
	inbox := t.TempDir()
	if err := store.UpdateConfig(func(cfg map[string]any) error {
		cfg["organize"] = map[string]any{"root": root, "inbox": inbox}
		cfg["music_dirs"] = []interface{}{root}
		return nil
	}); err != nil {
		t.Fatalf("写配置失败：%v", err)
	}
	src := filepath.Join(root, "歌手", "专辑", "a.flac")
	if err := os.MkdirAll(filepath.Dir(src), 0o755); err != nil {
		t.Fatal(err)
	}
	writeTestFLAC(t, src)
	led, err := intake.Default()
	if err != nil {
		t.Fatalf("打开账本失败：%v", err)
	}
	if _, err := led.Add(intake.Entry{
		Source: intake.SourceManual, Src: filepath.Join(inbox, "a.flac"), Dst: src, Status: intake.StatusPlaced,
	}); err != nil {
		t.Fatalf("写账本失败：%v", err)
	}
	calls := 0
	syncCalled := false
	res, fail := New().Organize.ApplyTag(OrganizeTagCommand{
		Src: src, Updates: map[string]string{"album": "x"},
		SyncIndex: func() error { syncCalled = true; return nil },
		Alive:     func() bool { calls++; return calls <= 2 },
	})
	if fail != nil {
		t.Fatalf("标签已写盘不应报失败：%+v", fail)
	}
	if !res.InLibrary || !res.Written || !res.Partial || res.Aborted != "manual_write_lease_expired" {
		t.Fatalf("应返回显式部分完成：%+v", res)
	}
	if syncCalled {
		t.Fatal("租约失效后不应继续同步曲库索引")
	}
}

func TestOrganizeTagBatchLastFileLeaseExpiryNotCanceled(t *testing.T) {
	inbox := t.TempDir()
	src := filepath.Join(inbox, "a.flac")
	writeTestFLAC(t, src)
	calls := 0
	res, fail := New().Organize.ApplyTagBatch(context.Background(), inbox, []string{src},
		OrganizeTagBatch{Updates: map[string]string{"album": "x"}}, func() bool {
			calls++
			return calls <= 2
		})
	if fail != nil {
		t.Fatalf("最后一首写完不应报校验错误：%+v", fail)
	}
	if res.Canceled || res.Updated != 1 || res.Skipped != 0 || res.Failed != 0 {
		t.Fatalf("最后一首写完后租约过期不应标记为取消：%+v", res)
	}
}

func TestOrganizeTagBatchWithInbox(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	inbox := t.TempDir()
	cfg := store.LoadConfig()
	cfg["organize"] = map[string]any{"inbox": inbox}
	if err := store.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	gotInbox, srcs, fail := New().Organize.TagBatchList([]interface{}{"a.flac", "a.flac", "b.flac"})
	if fail != nil || gotInbox != inbox || len(srcs) != 2 {
		t.Fatalf("批量列表不对：%q %v %v", gotInbox, srcs, fail)
	}
	tb, fail := New().Organize.TagBatchFrom(OrganizeTagBatchInput{Album: "新专辑"})
	if fail != nil || tb.Updates["album"] != "新专辑" {
		t.Fatalf("批量标签不对：%#v %v", tb, fail)
	}
}
