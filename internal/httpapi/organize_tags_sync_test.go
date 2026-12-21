package httpapi

// 「最近入库」改标签后必须同步曲库索引，否则工作台列表仍按旧索引回填，
// 用户会以为没保存成功。这里用真实音频文件验证标题/专辑/专辑艺人都刷新，
// 且专辑名变化后 album_id 按扫描口径重算，不会留在旧分组。

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/intake"
	"github.com/fanyan1026/MusicLibDoc/internal/library"
	"github.com/fanyan1026/MusicLibDoc/internal/media"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func TestIntakeItemExposesEditablePathAndFreshTitle(t *testing.T) {
	httpapiEnv(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "old-name.mp3")
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	e := intake.Entry{ID: "e1", Src: path, Dst: path, Status: intake.StatusScanned}
	tracks := map[string]core.Obj{path: {
		"name": "old-name.mp3", "tag_title": "改过的标题", "tag_artist": "改过的歌手",
		"artist": "改过的歌手", "album": "改过的专辑", "tag_album": "改过的专辑", "status": "bad",
		"track_no": "3", "disc": "1",
	}}
	r := httptest.NewRequest(http.MethodGet, "/api/intake/recent", nil)
	o := intakeItem(r, e, map[string]int{}, tracks)
	if core.Str(o["path"]) != path {
		t.Fatalf("path 必须回填为当前文件路径，实际 %q", core.Str(o["path"]))
	}
	if core.Str(o["title"]) != "改过的标题" {
		t.Fatalf("标题应取文件标签 tag_title，实际 %q", core.Str(o["title"]))
	}
	if core.Str(o["artist"]) != "改过的歌手" || core.Str(o["album"]) != "改过的专辑" {
		t.Fatalf("歌手/专辑未回填：artist=%q album=%q", core.Str(o["artist"]), core.Str(o["album"]))
	}
}

func TestVoidOldDstRejectsAllPreviousActiveRecords(t *testing.T) {
	led, err := intake.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(t.TempDir(), "same.mp3")
	first, err := led.Add(intake.Entry{Src: "src1", Dst: dst, Status: intake.StatusPlaced})
	if err != nil {
		t.Fatal(err)
	}
	second, err := led.Add(intake.Entry{Src: dst, Dst: dst, Status: intake.StatusScanned})
	if err != nil {
		t.Fatal(err)
	}
	newest, err := led.Add(intake.Entry{Src: "src3", Dst: dst, Status: intake.StatusPlaced})
	if err != nil {
		t.Fatal(err)
	}
	a := &organizeOne{dst: dst}
	lw := ledgerWarn{}
	a.voidOldDst(led, newest.ID, &lw)
	if lw.note != "" {
		t.Fatalf("作废旧记录不应报错：%s", lw.note)
	}
	for _, id := range []string{first.ID, second.ID} {
		e, ok := led.FindByID(id)
		if !ok || e.Status != intake.StatusReverted {
			t.Fatalf("旧记录 %s 应作废，实际 %q", id, e.Status)
		}
	}
	if e, _ := led.FindByID(newest.ID); e.Status != intake.StatusPlaced {
		t.Fatalf("新记录不应被作废，实际 %q", e.Status)
	}
}

func TestSyncLibraryIndexAfterOrganizeTagsRefreshesRecord(t *testing.T) {
	httpapiEnv(t)
	stubLibrary(t)
	dir := t.TempDir()
	audio := filepath.Join(dir, "sync.mp3")
	data, err := os.ReadFile(filepath.Join("..", "media", "testdata", "tone.mp3"))
	if err != nil {
		t.Fatalf("读取测试音频失败：%v", err)
	}
	if err := os.WriteFile(audio, data, 0o644); err != nil {
		t.Fatal(err)
	}
	oldTags := map[string]string{
		"title": "旧标题", "artist": "旧歌手", "album": "旧专辑", "album_artist": "旧艺人",
	}
	if err := media.WriteAudioTags(audio, oldTags, nil, false); err != nil {
		t.Fatalf("写入初始标签失败：%v", err)
	}
	rec := core.Obj{
		"id": scan.TrackID(audio), "name": "sync", "path": audio,
		"album_id": "aid-old", "artist_id": "ar-old",
		"album_artist": "旧艺人", "album_artist_tag": "旧艺人",
	}
	if err := library.Tracks.SaveBatch([]core.Obj{rec}, nil); err != nil {
		t.Fatalf("造曲库索引失败：%v", err)
	}
	t.Cleanup(func() {
		_ = store.UpdateTracksChange(func(_ core.Obj, ch *store.Change) { ch.DelTrack(core.Str(rec["id"])) })
	})

	newTags := map[string]string{
		"title": "新标题", "artist": "新歌手", "album": "新专辑", "album_artist": "新艺人",
	}
	if err := media.WriteAudioTags(audio, newTags, nil, false); err != nil {
		t.Fatalf("写入新标签失败：%v", err)
	}
	if err := syncLibraryIndexAfterOrganizeTagsWithRepo(audio, store.LoadConfig(), library.Tracks); err != nil {
		t.Fatalf("同步曲库索引失败：%v", err)
	}

	var got core.Obj
	for _, tr := range library.Tracks.List() {
		if core.Str(tr["path"]) == audio {
			got = tr
			break
		}
	}
	if got == nil {
		t.Fatal("同步后曲库索引里找不到该曲目")
	}
	if core.Str(got["title"]) != "新标题" {
		t.Fatalf("title 未刷新：%q", core.Str(got["title"]))
	}
	if core.Str(got["album"]) != "新专辑" || core.Str(got["album_artist_tag"]) != "新艺人" {
		t.Fatalf("专辑字段未刷新：album=%q album_artist=%q",
			core.Str(got["album"]), core.Str(got["album_artist_tag"]))
	}
	if core.Str(got["album_id"]) == "aid-old" || core.Str(got["album_id"]) == "" {
		t.Fatalf("专辑名变化后 album_id 应重算，实际 %q", core.Str(got["album_id"]))
	}
}
