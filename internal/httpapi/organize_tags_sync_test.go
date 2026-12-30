package httpapi

// 「最近入库」改标签后必须同步曲库索引，否则工作台列表仍按旧索引回填，
// 用户会以为没保存成功。这里用真实音频文件验证标题/专辑/专辑艺人都刷新，
// 且专辑名变化后 album_id 按扫描口径重算，不会留在旧分组。

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/app"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/httpkit"
	"github.com/fanyan1026/MusicLibDoc/internal/intake"
	"github.com/fanyan1026/MusicLibDoc/internal/library"
	"github.com/fanyan1026/MusicLibDoc/internal/media"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// trackRepoSpy 记录经注入仓储发生的保存，用来验证 handler 的同步闭包真正走了
// Server.App 的仓储，而不是绕过注入实例走默认 library.Tracks。
type trackRepoSpy struct {
	library.TrackRepository
	saves int
}

func (r *trackRepoSpy) SaveTracks(recs, bases []model.Track) error {
	r.saves++
	return r.TrackRepository.SaveTracks(recs, bases)
}

func TestIntakeItemExposesEditablePathAndFreshTitle(t *testing.T) {
	httpapiEnv(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "old-name.mp3")
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	e := intake.Entry{ID: "e1", Src: path, Dst: path, Status: intake.StatusScanned}
	tracks := map[string]model.Track{path: codec.TrackFromObj(map[string]any{
		"name": "old-name.mp3", "tag_title": "改过的标题", "tag_artist": "改过的歌手",
		"artist": "改过的歌手", "album": "改过的专辑", "tag_album": "改过的专辑", "status": "bad",
		"track_no": "3", "disc": "1",
	})}
	r := httptest.NewRequest(http.MethodGet, "/api/intake/recent", nil)
	o := app.New().Intake.BuildItem(e, map[string]int{}, tracks, GatewayViewer(r))
	if o.Path != path {
		t.Fatalf("path 必须回填为当前文件路径，实际 %q", o.Path)
	}
	if o.Title == nil || *o.Title != "改过的标题" {
		t.Fatalf("标题应取文件标签 tag_title，实际 %v", o.Title)
	}
	if o.Artist == nil || *o.Artist != "改过的歌手" || o.Album == nil || *o.Album != "改过的专辑" {
		t.Fatalf("歌手/专辑未回填：artist=%v album=%v", o.Artist, o.Album)
	}
}

func TestSyncLibraryIndexAfterOrganizeTagsRefreshesRecord(t *testing.T) {
	dir := cueEnv(t, true)
	stubLibrary(t)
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
	rec := map[string]any{
		"id": scan.TrackID(audio), "name": "sync", "path": audio,
		"album_id": "aid-old", "artist_id": "ar-old",
		"album_artist": "旧艺人", "album_artist_tag": "旧艺人",
	}
	if err := saveHTTPTestTracks([]map[string]any{rec}, nil); err != nil {
		t.Fatalf("造曲库索引失败：%v", err)
	}
	t.Cleanup(func() {
		_ = store.UpdateTracksChange(func(_ map[string]model.Track, ch *store.Change) { ch.DelTrack(core.Str(rec["id"])) })
	})
	led, err := intake.Default()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := led.Add(intake.Entry{
		Source: intake.SourceAuto, Src: audio, Dst: audio, Status: intake.StatusScanned,
	}); err != nil {
		t.Fatalf("写入库账本目标失败：%v", err)
	}

	repo := &trackRepoSpy{TrackRepository: library.Tracks}
	srv := NewServer()
	srv.App = app.NewWithTracks(repo)
	recorder := httptest.NewRecorder()
	req := newAdminRequest(http.MethodPost, "/api/organize/tags", postJSONBody(t, map[string]any{
		"src":   audio,
		"title": "新标题", "artist": "新歌手",
		"album": "新专辑", "album_artist": "新艺人",
	}))
	httpkit.Handle(srv.organizeTags).ServeHTTP(recorder, req)
	if recorder.Code != http.StatusOK {
		t.Fatalf("改标签接口应 200，实际 %d：%s", recorder.Code, recorder.Body.String())
	}
	var resp organizeTagsResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &resp); err != nil {
		t.Fatalf("解析改标签响应失败：%v", err)
	}
	if !resp.OK || !resp.InLibrary || !resp.Written || resp.Partial {
		t.Fatalf("改标签响应不符合预期：%+v", resp)
	}
	if repo.saves == 0 {
		t.Fatal("同步曲库索引应通过 Server.App 注入的仓储保存，不能绕过到默认仓储")
	}

	var got map[string]any
	for _, tr := range library.Tracks.ListTracks() {
		if filepath.Clean(tr.Path) == audio {
			got = codec.Obj(tr)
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
