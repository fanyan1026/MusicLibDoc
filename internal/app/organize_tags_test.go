package app

import (
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func TestOrganizeTagBatchValidation(t *testing.T) {
	if _, _, fail := OrganizeTagBatchList(nil); fail == nil {
		t.Fatal("空 srcs 应失败")
	}
	if _, fail := OrganizeTagBatchFrom(core.Obj{}); fail == nil || fail.Code != "organize_tags_empty" {
		t.Fatalf("空标签应失败：%#v", fail)
	}
	if _, fail := OrganizeTagBatchCover("不是 base64"); fail == nil || fail.Code != "cover_invalid_base64" {
		t.Fatalf("非法封面应失败：%#v", fail)
	}
	if _, fail := OrganizeTagBatchCover("data:image/jpeg;base64,"); fail == nil || fail.Code != "cover_empty" {
		t.Fatalf("空封面应失败：%#v", fail)
	}
	if _, fail := ApplyOrganizeTagBatch("", nil, OrganizeTagBatch{Updates: map[string]string{"album": "x"}}); fail == nil || fail.Code != "organize_files_empty" {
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

func TestOrganizeTagBatchWithInbox(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	inbox := t.TempDir()
	cfg := store.LoadConfig()
	cfg["organize"] = core.Obj{"inbox": inbox}
	if err := store.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	gotInbox, srcs, fail := OrganizeTagBatchList([]interface{}{"a.flac", "a.flac", "b.flac"})
	if fail != nil || gotInbox != inbox || len(srcs) != 2 {
		t.Fatalf("批量列表不对：%q %v %v", gotInbox, srcs, fail)
	}
	tb, fail := OrganizeTagBatchFrom(core.Obj{"album": "新专辑"})
	if fail != nil || tb.Updates["album"] != "新专辑" {
		t.Fatalf("批量标签不对：%#v %v", tb, fail)
	}
}
