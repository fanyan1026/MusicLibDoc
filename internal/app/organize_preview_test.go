package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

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
	got := New().Organize.PreviewItems(items, func(p string) bool { return p != "/secret/b.mp3" })
	if len(got) != 1 {
		t.Fatalf("ACL 过滤后应剩 1 条，got %d", len(got))
	}
	it := got[0]
	if it.Lyric != "a.lrc" || it.Cover != "" {
		t.Fatalf("随行文件投影错误：%+v", it)
	}
	if !it.Warn {
		t.Fatalf("有备注且无冲突应标记为警告：%+v", it)
	}
	if it.Src != "/in/a.mp3" || it.Dst != "/lib/a.mp3" || it.Name != "a.mp3" {
		t.Fatalf("路径字段投影错误：%+v", it)
	}
	if it.Dir != "/lib" || it.AlbumArtist != "" || it.TargetQuality != 0 {
		t.Fatalf("其余字段投影错误：%+v", it)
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
	got := New().Organize.PreviewSummary(res)
	if got.Total != 3 || got.Ready != 1 || got.Conflicts != 1 || got.Uncertain != 1 {
		t.Fatalf("汇总计数错误：%+v", got)
	}
	if got.InboxTotal != 5 || got.Limit != 2 || !got.Truncated {
		t.Fatalf("截断信息错误：%+v", got)
	}
}

func TestOrganizePreviewJSONContract(t *testing.T) {
	raw, err := json.Marshal(OrganizePreviewItem{Src: "/in/a.mp3", Reused: "/lib/old", Notes: []string{"n"}})
	if err != nil {
		t.Fatal(err)
	}
	var item map[string]interface{}
	if err := json.Unmarshal(raw, &item); err != nil {
		t.Fatal(err)
	}
	if item["reused"] != "/lib/old" || item["warn"] != false {
		t.Fatalf("预览条目字段协议变化：%v", item)
	}
	for _, key := range []string{"src", "dst", "dir", "target_quality", "album_artist", "dir_hint", "blocked", "lyric", "cover"} {
		if _, ok := item[key]; !ok {
			t.Fatalf("预览条目缺少字段 %q：%v", key, item)
		}
	}
	summary, _ := json.Marshal(New().Organize.PreviewSummary(&organize.CollectResult{Total: 5, Limit: 2}))
	var sum map[string]interface{}
	if err := json.Unmarshal(summary, &sum); err != nil || sum["inbox_total"] != float64(5) || sum["truncated"] != true {
		t.Fatalf("汇总字段协议变化：%s %v", summary, err)
	}
	style, _ := json.Marshal(OrganizeStyleView{Root: "/music", Tracks: 2})
	var sm map[string]interface{}
	if err := json.Unmarshal(style, &sm); err != nil || sm["root"] != "/music" {
		t.Fatalf("风格字段协议变化：%s %v", style, err)
	}
	if _, ok := sm["detected"]; ok {
		t.Fatalf("未反推出风格时不应出现 detected：%s", style)
	}
}

func TestBuildOrganizePreviewMasksViewerPaths(t *testing.T) {
	res := &organize.CollectResult{
		Inbox: "/vol1/1000/inbox",
		Root:  "/vol1/1000/music",
		Items: []organize.Item{{
			Src: "/vol1/1000/inbox/a.flac", Dst: "/vol1/1000/music/a.flac", DstDir: "/vol1/1000/music",
			Reason:    "open /vol1/1000/inbox/a.flac: denied",
			ReadError: "open /vol1/1000/inbox/a.flac: input/output error", ReadErrorCode: "read_failed",
		}},
		Warnings: []string{"无法进入 /vol1/1000/inbox/secret"},
	}
	viewer := New().Organize.BuildPreview(res, true)
	if viewer.Inbox != "inbox" || viewer.Root != "music" || len(viewer.Items) != 1 {
		t.Fatalf("访客路径应脱敏为名称：%+v", viewer)
	}
	if strings.Contains(viewer.Items[0].Reason, "/vol1") || strings.Contains(viewer.Items[0].ReadError, "/vol1") || strings.Contains(viewer.Warnings[0], "/vol1") {
		t.Fatalf("访客备注/读取错误/警告仍泄漏绝对路径：%+v", viewer)
	}
	if viewer.Items[0].ReadErrorCode != "read_failed" || !strings.Contains(viewer.Items[0].ReadError, "a.flac") {
		t.Fatalf("访客读取错误应保留错误码和文件名：%+v", viewer.Items[0])
	}
	admin := New().Organize.BuildPreview(res, false)
	if admin.Inbox != res.Inbox || admin.Root != res.Root || admin.Items[0].Reason != res.Items[0].Reason || admin.Items[0].ReadError != res.Items[0].ReadError {
		t.Fatalf("管理员预览不应被脱敏：%+v", admin)
	}
}

func TestApplyOrganizeTagRejectsInvalidInput(t *testing.T) {
	dir := t.TempDir()
	if _, fail := New().Organize.ApplyTag(OrganizeTagCommand{Inbox: dir}); fail == nil || fail.Code != "missing_src_path" {
		t.Fatalf("空路径应拒绝：%+v", fail)
	}
	if _, fail := New().Organize.ApplyTag(OrganizeTagCommand{Src: filepath.Join(dir, "x.mp3")}); fail == nil || fail.Code != "organize_inbox_unset" {
		t.Fatalf("未配置待整理目录应拒绝：%+v", fail)
	}
	outside := filepath.Join(t.TempDir(), "x.mp3")
	if _, fail := New().Organize.ApplyTag(OrganizeTagCommand{Src: outside, Inbox: dir}); fail == nil || fail.Code != "organize_path_not_allowed" {
		t.Fatalf("目录外路径应拒绝：%+v", fail)
	}
	txt := filepath.Join(dir, "x.txt")
	if err := os.WriteFile(txt, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, fail := New().Organize.ApplyTag(OrganizeTagCommand{Src: txt, Inbox: dir, Updates: map[string]string{"title": "x"}}); fail == nil || fail.Code != "unsupported_audio_format" {
		t.Fatalf("非音频应拒绝：%+v", fail)
	}
	mp3 := filepath.Join(dir, "x.mp3")
	if err := os.WriteFile(mp3, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, fail := New().Organize.ApplyTag(OrganizeTagCommand{Src: mp3, Inbox: dir}); fail == nil || fail.Code != "organize_tags_empty" {
		t.Fatalf("空更新应拒绝：%+v", fail)
	}
	if _, fail := New().Organize.ApplyTag(OrganizeTagCommand{Src: filepath.Join(dir, "missing.mp3"), Inbox: dir, Updates: map[string]string{"title": "x"}}); fail == nil || fail.Code != "file_not_regular" {
		t.Fatalf("不存在文件应拒绝：%+v", fail)
	}
}

// 待整理目录内嵌套的软链目录/文件不能把改标签写穿到 inbox 之外。
func TestOrganizeTagRejectsSymlinkEscape(t *testing.T) {
	base := t.TempDir()
	inbox := filepath.Join(base, "inbox")
	outside := filepath.Join(base, "outside")
	if err := os.MkdirAll(inbox, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(outside, "secret.mp3")
	if err := os.WriteFile(target, []byte("original"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(inbox, "linkdir")); err != nil {
		t.Skipf("当前系统不允许创建目录软链: %v", err)
	}
	nested := filepath.Join(inbox, "linkdir", "secret.mp3")
	if _, fail := New().Organize.ApplyTag(OrganizeTagCommand{
		Src: nested, Inbox: inbox, Updates: map[string]string{"title": "x"},
	}); fail == nil || fail.Code != "organize_path_not_allowed" {
		t.Fatalf("经软链目录指向 inbox 外的路径应拒绝：%+v", fail)
	}
	if fail := organizeTagBatchOne(inbox, nested); fail == nil || fail.Code != "batch_outside_unsorted" {
		t.Fatalf("批量改标签应拒绝 inbox 外软链路径：%+v", fail)
	}

	// 最终文件名本身是软链时同样拒绝，即使词法路径看起来就在 inbox 内。
	fileLink := filepath.Join(inbox, "file.mp3")
	if err := os.Symlink(target, fileLink); err != nil {
		t.Skipf("当前系统不允许创建文件软链: %v", err)
	}
	if _, fail := New().Organize.ApplyTag(OrganizeTagCommand{
		Src: fileLink, Inbox: inbox, Updates: map[string]string{"title": "x"},
	}); fail == nil || fail.Code != "organize_path_not_allowed" {
		t.Fatalf("软链文件应拒绝：%+v", fail)
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != "original" {
		t.Fatalf("目录外目标文件不应被改写：%q err=%v", got, err)
	}

	// 普通文件仍应通过校验；inbox 根目录本身是软链时也仍放行。
	okFile := filepath.Join(inbox, "ok.mp3")
	if err := os.WriteFile(okFile, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if fail := organizeTagBatchOne(inbox, okFile); fail != nil {
		t.Fatalf("正常 inbox 文件不应被拒绝：%+v", fail)
	}
	logicalRoot := filepath.Join(base, "inbox-link")
	if err := os.Symlink(inbox, logicalRoot); err == nil {
		if !organizeTagInInbox(logicalRoot, filepath.Join(logicalRoot, "ok.mp3")) {
			t.Fatal("软链根 inbox 下的正常文件应放行")
		}
	}
}
