package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/organize"
)

func TestOrganizePreviewItemsFiltersAndProjects(t *testing.T) {
	items := []organize.Item{
		{
			Src: "/in/a.mp3", Dst: "/lib/a.mp3", DstDir: "/lib", DstName: "a.mp3",
			Ext: ".mp3", Title: "A", Lyric: "/in/a.lrc", Notes: []string{"缺年份"},
		},
		{Src: "/secret/b.mp3", Dst: "/lib/b.mp3"},
	}
	got := OrganizePreviewItems(items, func(p string) bool { return p != "/secret/b.mp3" })
	if len(got) != 1 {
		t.Fatalf("ACL 过滤后应剩 1 条，got %d", len(got))
	}
	it := got[0]
	if it["lyric"] != "a.lrc" || it["cover"] != "" {
		t.Fatalf("随行文件投影错误：%v", it)
	}
	if it["warn"] != true {
		t.Fatalf("有备注且无冲突应标记为警告：%v", it)
	}
	if it["src"] != "/in/a.mp3" || it["dst"] != "/lib/a.mp3" || it["name"] != "a.mp3" {
		t.Fatalf("路径字段投影错误：%v", it)
	}
}

func TestOrganizePreviewSummaryCountsTruncation(t *testing.T) {
	res := &organize.CollectResult{
		Total: 5,
		Limit: 2,
		Items: []organize.Item{
			{Src: "/in/a.mp3"},
			{Src: "/in/b.mp3", Conflict: "exists"},
			{Src: "/in/c.mp3", Conflict: "unknown"},
		},
	}
	got := OrganizePreviewSummary(res)
	if got["total"] != 3 || got["ready"] != 1 || got["conflicts"] != 1 || got["uncertain"] != 1 {
		t.Fatalf("汇总计数错误：%v", got)
	}
	if got["inbox_total"] != 5 || got["limit"] != 2 || got["truncated"] != true {
		t.Fatalf("截断信息错误：%v", got)
	}
}

func TestApplyOrganizeTagRejectsInvalidInput(t *testing.T) {
	dir := t.TempDir()
	cfg := core.Obj{"organize": core.Obj{"inbox": dir}}
	if _, fail := ApplyOrganizeTag(OrganizeTagCommand{Cfg: cfg}); fail == nil || fail.Code != "missing_src_path" {
		t.Fatalf("空路径应拒绝：%+v", fail)
	}
	if _, fail := ApplyOrganizeTag(OrganizeTagCommand{Src: filepath.Join(dir, "x.mp3")}); fail == nil || fail.Code != "organize_inbox_unset" {
		t.Fatalf("未配置待整理目录应拒绝：%+v", fail)
	}
	outside := filepath.Join(t.TempDir(), "x.mp3")
	if _, fail := ApplyOrganizeTag(OrganizeTagCommand{Src: outside, Cfg: cfg}); fail == nil || fail.Code != "organize_path_not_allowed" {
		t.Fatalf("目录外路径应拒绝：%+v", fail)
	}
	txt := filepath.Join(dir, "x.txt")
	if err := os.WriteFile(txt, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, fail := ApplyOrganizeTag(OrganizeTagCommand{Src: txt, Cfg: cfg, Updates: map[string]string{"title": "x"}}); fail == nil || fail.Code != "unsupported_audio_format" {
		t.Fatalf("非音频应拒绝：%+v", fail)
	}
	mp3 := filepath.Join(dir, "x.mp3")
	if err := os.WriteFile(mp3, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, fail := ApplyOrganizeTag(OrganizeTagCommand{Src: mp3, Cfg: cfg}); fail == nil || fail.Code != "organize_tags_empty" {
		t.Fatalf("空更新应拒绝：%+v", fail)
	}
	if _, fail := ApplyOrganizeTag(OrganizeTagCommand{Src: filepath.Join(dir, "missing.mp3"), Cfg: cfg, Updates: map[string]string{"title": "x"}}); fail == nil || fail.Code != "file_not_regular" {
		t.Fatalf("不存在文件应拒绝：%+v", fail)
	}
}
