package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func TestOrganizeTagBatchValidation(t *testing.T) {
	if _, _, fail := OrganizeTagBatchList(nil); fail == nil {
		t.Fatal("空 srcs 应失败")
	}
	if _, fail := OrganizeTagBatchFrom(OrganizeTagBatchInput{}); fail == nil || fail.Code != "organize_tags_empty" {
		t.Fatalf("空标签应失败：%#v", fail)
	}
	if _, fail := OrganizeTagBatchCover("不是 base64"); fail == nil || fail.Code != "cover_invalid_base64" {
		t.Fatalf("非法封面应失败：%#v", fail)
	}
	if _, fail := OrganizeTagBatchCover("data:image/jpeg;base64,"); fail == nil || fail.Code != "cover_empty" {
		t.Fatalf("空封面应失败：%#v", fail)
	}
	if _, fail := ApplyOrganizeTagBatch(context.Background(), "", nil, OrganizeTagBatch{Updates: map[string]string{"album": "x"}}); fail == nil || fail.Code != "organize_files_empty" {
		t.Fatalf("空文件列表应失败：%#v", fail)
	}
	if fail := organizeTagBatchOne("/vol/inbox", "/vol/out/a.flac"); fail == nil || fail.Code != "batch_outside_unsorted" {
		t.Fatalf("目录外文件应失败：%#v", fail)
	}
	if fail := organizeTagBatchOne("/vol/inbox", "/vol/inbox/missing.flac"); fail == nil || fail.Code != "file_not_regular" {
		t.Fatalf("不存在文件应失败：%#v", fail)
	}
}

func TestOrganizeTagBatchCover(t *testing.T) {
	raw := "data:image/jpeg;base64," + strings.Repeat("A", 16)
	if _, fail := OrganizeTagBatchCover(raw); fail == nil {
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
	res, fail := ApplyOrganizeTagBatch(ctx, inbox, srcs, OrganizeTagBatch{Updates: map[string]string{"album": "x"}})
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
	res, fail := ApplyOrganizeTagBatch(context.Background(), inbox, srcs, OrganizeTagBatch{Updates: map[string]string{"album": "x"}}, func() bool {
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
	libTarget, fail := ApplyOrganizeTag(OrganizeTagCommand{
		Src: src, Inbox: inbox, Updates: map[string]string{"album": "x"},
		Alive: func() bool { calls++; return calls <= 2 },
	})
	if fail != nil || libTarget {
		t.Fatalf("待整理文件标签已写完时租约过期不应报失败：lib=%v fail=%+v", libTarget, fail)
	}
}

func TestTagWrittenLeaseFailSemantics(t *testing.T) {
	if got := tagWrittenLeaseFail(false, OrganizeTagCommand{SyncIndex: func() error { return nil }}); got != nil {
		t.Fatalf("待整理文件不需要同步索引：%+v", got)
	}
	if got := tagWrittenLeaseFail(true, OrganizeTagCommand{}); got != nil {
		t.Fatalf("没有 SyncIndex 时没有索引需要同步：%+v", got)
	}
	fail := tagWrittenLeaseFail(true, OrganizeTagCommand{SyncIndex: func() error { return nil }})
	if fail == nil || fail.Status != 409 || fail.Code != "tags_saved_index_failed" ||
		!strings.Contains(fail.Msg, "标签已写入") || !strings.Contains(fail.Msg, "索引未同步") {
		t.Fatalf("库内曲目应返回“已写入但索引未同步”：%+v", fail)
	}
}

func TestOrganizeTagBatchLastFileLeaseExpiryNotCanceled(t *testing.T) {
	inbox := t.TempDir()
	src := filepath.Join(inbox, "a.flac")
	writeTestFLAC(t, src)
	calls := 0
	res, fail := ApplyOrganizeTagBatch(context.Background(), inbox, []string{src},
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
	gotInbox, srcs, fail := OrganizeTagBatchList([]interface{}{"a.flac", "a.flac", "b.flac"})
	if fail != nil || gotInbox != inbox || len(srcs) != 2 {
		t.Fatalf("批量列表不对：%q %v %v", gotInbox, srcs, fail)
	}
	tb, fail := OrganizeTagBatchFrom(OrganizeTagBatchInput{Album: "新专辑"})
	if fail != nil || tb.Updates["album"] != "新专辑" {
		t.Fatalf("批量标签不对：%#v %v", tb, fail)
	}
}
