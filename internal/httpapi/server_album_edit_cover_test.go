package httpapi

// 两个「一按就改音频标签」的写接口：/api/tracks/tags/edit 按目录批量改
// 专辑名/专辑艺人/演唱者，/api/album/meta/edit 按 album_id 整张改元数据。
// 覆盖预检不写盘、无改动跳过、不可写格式计入失败、写完之后
// 曲库与磁盘一致，这几条都属于「错了就把用户文件改坏」的路径。

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/fanyan1026/MusicLibDoc/internal/albummeta"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/media"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
	"github.com/fanyan1026/MusicLibDoc/internal/pathguard"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
	"github.com/fanyan1026/MusicLibDoc/internal/trimapi"
)

// minimalWAVBytes 造一个能被 media 读写标签的最小 WAV（44 字节头 + 4 字节数据）。
func minimalWAVBytes() []byte {
	const (
		sampleRate = 44100
		channels   = 1
		bits       = 16
		dataSize   = 4
	)
	var b bytes.Buffer
	b.WriteString("RIFF")
	_ = binary.Write(&b, binary.LittleEndian, uint32(36+dataSize))
	b.WriteString("WAVE")
	b.WriteString("fmt ")
	_ = binary.Write(&b, binary.LittleEndian, uint32(16))
	_ = binary.Write(&b, binary.LittleEndian, uint16(1))
	_ = binary.Write(&b, binary.LittleEndian, uint16(channels))
	_ = binary.Write(&b, binary.LittleEndian, uint32(sampleRate))
	_ = binary.Write(&b, binary.LittleEndian, uint32(sampleRate*channels*bits/8))
	_ = binary.Write(&b, binary.LittleEndian, uint16(channels*bits/8))
	_ = binary.Write(&b, binary.LittleEndian, uint16(bits))
	b.WriteString("data")
	_ = binary.Write(&b, binary.LittleEndian, uint32(dataSize))
	b.Write([]byte{0, 0, 0, 0})
	return b.Bytes()
}

// tagEditFixture 造一张两首曲目的专辑：真实可写 WAV + 完整曲库记录。
// album_id 由调用方给唯一值：内存曲库在用例之间不会清空，共用同一个 id
// 会把别的用例的记录一起选进来（tag_writable / album 都是旧值）。
func tagEditFixture(t *testing.T, albumID string) (albumDir string, ids []string) {
	t.Helper()
	httpapiEnv(t)
	stubLibrary(t)
	root := t.TempDir()
	cfg := store.LoadConfig()
	cfg["music_dirs"] = []interface{}{root}
	if err := store.SaveConfig(cfg); err != nil {
		t.Fatalf("保存配置失败：%v", err)
	}
	waitDirCheckIdle(t)
	albumDir = filepath.Join(root, "歌手", "专辑")
	if err := os.MkdirAll(albumDir, 0o755); err != nil {
		t.Fatal(err)
	}
	var recs []map[string]any
	for i, name := range []string{"01 第一首", "02 第二首"} {
		path := filepath.Join(albumDir, name+".wav")
		if err := os.WriteFile(path, minimalWAVBytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		rec := map[string]any{
			"id": scan.TrackID(path), "name": name, "title": name, "path": path,
			"album": "旧专辑", "album_name": "旧专辑", "album_display": "旧专辑",
			"album_dir": albumDir, "album_id": albumID,
			"album_artist": "旧艺人", "album_artist_tag": "旧艺人",
			"artist": "旧歌手", "track_no": string(rune('1' + i)),
			"tag_writable": true,
		}
		recs = append(recs, rec)
		ids = append(ids, core.Str(rec["id"]))
	}
	if err := saveHTTPTestTracks(recs, nil); err != nil {
		t.Fatalf("造曲库失败：%v", err)
	}
	// 内存曲库跨用例共享：不把这几条删掉，后面的地区识别等任务会在它们身上
	// 发起网络查询，把别人的用例拖到超时。
	t.Cleanup(func() {
		_ = store.UpdateTracksChange(func(_ map[string]model.Track, ch *store.Change) {
			for _, id := range ids {
				ch.DelTrack(id)
			}
		})
	})
	return albumDir, ids
}

// 按目录批量改专辑名：预检不写盘，实写要同时改音频标签与曲库，重复提交不重复写。
func TestTracksTagsEditDryRunThenWrite(t *testing.T) {
	albumDir, ids := tagEditFixture(t, "alb-tags-dry")
	audio := filepath.Join(albumDir, "01 第一首.wav")

	rec := serveAdmin(t, http.MethodPost, "/api/tracks/tags/edit", postJSONBody(t, map[string]any{
		"dir": albumDir, "album_name": "新专辑", "dry_run": true,
	}))
	if rec.Code != http.StatusOK {
		t.Fatalf("预检应 200，实际 %d：%s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	if core.NumOr(body["changed"], -1) != 2 || body["dry_run"] != true {
		t.Fatalf("预检应预告两条改动：%v", body)
	}
	if info, err := media.ReadAudio(audio); err != nil {
		t.Fatalf("读音频失败：%v", err)
	} else if info.Album == "新专辑" {
		t.Fatal("预检不该写音频标签")
	}
	if core.Str(httpTestTrackObj(ids[0])["album"]) != "旧专辑" {
		t.Fatal("预检不该改曲库")
	}

	rec = serveAdmin(t, http.MethodPost, "/api/tracks/tags/edit", postJSONBody(t, map[string]any{
		"dir": albumDir, "album_name": "新专辑", "dry_run": false,
	}))
	if rec.Code != http.StatusOK {
		t.Fatalf("实写应 200，实际 %d：%s", rec.Code, rec.Body.String())
	}
	body = decodeBody(t, rec)
	if core.NumOr(body["changed"], -1) != 2 || len(body["failed"].([]interface{})) != 0 {
		t.Fatalf("两条都应写入成功：%v", body)
	}
	for _, id := range ids {
		if got := core.Str(httpTestTrackObj(id)["album"]); got != "新专辑" {
			t.Fatalf("曲库专辑名没更新：%q", got)
		}
	}
	info, err := media.ReadAudio(audio)
	if err != nil {
		t.Fatalf("读音频失败：%v", err)
	}
	if info.Album != "新专辑" {
		t.Fatalf("音频标签没写入：%q", info.Album)
	}

	// 再提交同样的值：没有变化就不该逐首重写（changed=0）。
	rec = serveAdmin(t, http.MethodPost, "/api/tracks/tags/edit", postJSONBody(t, map[string]any{
		"dir": albumDir, "album_name": "新专辑", "dry_run": false,
	}))
	if body := decodeBody(t, rec); core.NumOr(body["changed"], -1) != 0 {
		t.Fatalf("无改动时不该计改动：%v", body)
	}
}

// 逐首 items 覆盖标题/曲序：每首各不相同，不能再被公共 title/track 套成同一值。
func TestTracksTagsEditPerTrackItems(t *testing.T) {
	albumDir, ids := tagEditFixture(t, "alb-tags-items")
	rec := serveAdmin(t, http.MethodPost, "/api/tracks/tags/edit", postJSONBody(t, map[string]any{
		"dir": albumDir, "dry_run": true,
		"items": []map[string]any{
			{"id": ids[0], "title": "新标题一", "track": "01"},
			{"id": ids[1], "title": "新标题二", "track": "02"},
		},
	}))
	if rec.Code != http.StatusOK {
		t.Fatalf("预检应 200，实际 %d：%s", rec.Code, rec.Body.String())
	}
	if body := decodeBody(t, rec); core.NumOr(body["changed"], -1) != 2 || core.NumOr(body["count"], -1) != 2 {
		t.Fatalf("预检应预告两首改动且 count/total 为选中数：%v", body)
	}
	if got := core.Str(httpTestTrackObj(ids[0])["title"]); got == "新标题一" {
		t.Fatal("预检不该改曲库")
	}

	rec = serveAdmin(t, http.MethodPost, "/api/tracks/tags/edit", postJSONBody(t, map[string]any{
		"dir": albumDir, "dry_run": false,
		"items": []map[string]any{
			{"id": ids[0], "title": "新标题一", "track": "01"},
			{"id": ids[1], "title": "新标题二", "track": "02"},
		},
	}))
	if rec.Code != http.StatusOK {
		t.Fatalf("实写应 200，实际 %d：%s", rec.Code, rec.Body.String())
	}
	if body := decodeBody(t, rec); core.NumOr(body["changed"], -1) != 2 {
		t.Fatalf("两首标题/曲序都应改动：%v", body)
	}
	if got := core.Str(httpTestTrackObj(ids[0])["title"]); got != "新标题一" {
		t.Fatalf("第一首标题没写入曲库：%q", got)
	}
	if got := core.Str(httpTestTrackObj(ids[1])["title"]); got != "新标题二" {
		t.Fatalf("第二首标题没写入曲库：%q", got)
	}
	info, err := media.ReadAudio(filepath.Join(albumDir, "02 第二首.wav"))
	if err != nil {
		t.Fatalf("读音频失败：%v", err)
	}
	if info.Title != "新标题二" {
		t.Fatalf("音频标签标题没写入：%q", info.Title)
	}
	// 同样的 items 再提交一次：无改动。
	rec = serveAdmin(t, http.MethodPost, "/api/tracks/tags/edit", postJSONBody(t, map[string]any{
		"dir": albumDir, "dry_run": false,
		"items": []map[string]any{
			{"id": ids[0], "title": "新标题一", "track": "01"},
			{"id": ids[1], "title": "新标题二", "track": "02"},
		},
	}))
	if body := decodeBody(t, rec); core.NumOr(body["changed"], -1) != 0 {
		t.Fatalf("重复提交不该再计改动：%v", body)
	}
	// 逐首标题超长要 400。
	rec = serveAdmin(t, http.MethodPost, "/api/tracks/tags/edit", postJSONBody(t, map[string]any{
		"dir": albumDir, "dry_run": false,
		"items": []map[string]any{{"id": ids[0], "title": strings.Repeat("长", 301)}},
	}))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("超长标题应 400，实际 %d：%s", rec.Code, rec.Body.String())
	}
}

// 曲序数字等价（标签 "01" vs 建议 "1"）不算改动，避免「按预览写入」反复重写同一首。
func TestTracksTagsEditTrackNoNumericEquivalent(t *testing.T) {
	albumDir, ids := tagEditFixture(t, "alb-tags-trackno")
	if err := store.UpdateTracksChange(func(tracks map[string]model.Track, ch *store.Change) {
		rec := codec.Obj(tracks[ids[0]])
		rec["track_no"] = "01"
		ch.SetTrack(ids[0], codec.TrackFromObj(rec))
	}); err != nil {
		t.Fatalf("改曲序失败：%v", err)
	}
	if got := core.Str(httpTestTrackObj(ids[0])["track_no"]); got != "01" {
		t.Fatalf("前置条件没成立：曲库曲序应为 01，实际 %q", got)
	}
	rec := serveAdmin(t, http.MethodPost, "/api/tracks/tags/edit", postJSONBody(t, map[string]any{
		"dir": albumDir, "dry_run": false,
		"items": []map[string]any{{"id": ids[0], "track": "1"}},
	}))
	if rec.Code != http.StatusOK {
		t.Fatalf("等价曲序应 200，实际 %d：%s", rec.Code, rec.Body.String())
	}
	if body := decodeBody(t, rec); core.NumOr(body["changed"], -1) != 0 {
		t.Fatalf("01 与 1 数字等价，不该算改动：%v", body)
	}
	// 真不同的曲序仍要写入。
	rec = serveAdmin(t, http.MethodPost, "/api/tracks/tags/edit", postJSONBody(t, map[string]any{
		"dir": albumDir, "dry_run": false,
		"items": []map[string]any{{"id": ids[0], "track": "3"}},
	}))
	if body := decodeBody(t, rec); rec.Code != http.StatusOK || core.NumOr(body["changed"], -1) != 1 {
		t.Fatalf("改成 3 应计 1 首改动：code=%d %s", rec.Code, rec.Body.String())
	}
}

// 批量改标签的拒绝路径与「不可写格式计入失败」。
func TestTracksTagsEditRejectionsAndFailures(t *testing.T) {
	albumDir, ids := tagEditFixture(t, "alb-tags-reject")

	cases := []struct {
		name string
		body map[string]any
		want int
		code string
	}{
		{"缺目录", map[string]any{"album_name": "x"}, http.StatusBadRequest, "missing_dir_path"},
		{"什么都没给", map[string]any{"dir": albumDir}, http.StatusBadRequest, "album_meta_empty"},
		{"目录不在曲库", map[string]any{"dir": t.TempDir(), "album_name": "x"}, http.StatusNotFound, "directory_empty"},
		{"勾选曲目不在目录下", map[string]any{"dir": albumDir, "album_name": "x", "ids": []string{"nope"}},
			http.StatusNotFound, "directory_tracks_not_found"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rec := serveAdmin(t, http.MethodPost, "/api/tracks/tags/edit", postJSONBody(t, c.body))
			if rec.Code != c.want {
				t.Fatalf("应 %d，实际 %d：%s", c.want, rec.Code, rec.Body.String())
			}
			if c.code != "" {
				if got := decodeErrCode(t, rec); got != c.code {
					t.Fatalf("code=%q，应为 %q", got, c.code)
				}
			}
		})
	}

	// 不可写格式：歌词/封面之类不支持的容器必须逐首报失败，而不是静默成功。
	rec := httpTestTrackObj(ids[0])
	rec["tag_writable"] = false
	if err := saveHTTPTestTracks([]map[string]any{rec}, nil); err != nil {
		t.Fatal(err)
	}
	resp := serveAdmin(t, http.MethodPost, "/api/tracks/tags/edit", postJSONBody(t, map[string]any{
		"dir": albumDir, "album_name": "又一个专辑", "dry_run": false,
	}))
	body := decodeBody(t, resp)
	failed, _ := body["failed"].([]interface{})
	if len(failed) != 1 {
		t.Fatalf("不可写的那一首应计入失败：%v", body)
	}
	items, _ := body["error_items"].([]interface{})
	if len(items) != 1 {
		t.Fatalf("失败项应带结构化 error_items：%v", body)
	}
	item, _ := items[0].(map[string]interface{})
	if core.Str(item["error_code"]) != "tags_unsupported_format" {
		t.Fatalf("错误码不对：%v", item)
	}
}

// 整张改元数据：写标签 + 回填曲库 + 元数据迁到重算后的 album_id。
func TestAlbumMetaEditWritesTagsAndMigratesMeta(t *testing.T) {
	albumDir, ids := tagEditFixture(t, "alb-meta")

	rec := serveAdmin(t, http.MethodPost, "/api/album/meta/edit", postJSONBody(t, map[string]any{
		"album_id": "alb-meta", "album_name": "改后专辑", "album_artist": "改后艺人",
	}))
	if rec.Code != http.StatusOK {
		t.Fatalf("应 200，实际 %d：%s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	if core.NumOr(body["changed"], -1) != 2 || len(body["failed"].([]interface{})) != 0 {
		t.Fatalf("两首都应成功：%v", body)
	}

	first := httpTestTrackObj(ids[0])
	if core.Str(first["album"]) != "改后专辑" || core.Str(first["album_artist_tag"]) != "改后艺人" {
		t.Fatalf("曲库字段没回填：%v", first)
	}
	info, err := media.ReadAudio(filepath.Join(albumDir, "01 第一首.wav"))
	if err != nil {
		t.Fatalf("读音频失败：%v", err)
	}
	if info.Album != "改后专辑" || info.AlbumArtist != "改后艺人" {
		t.Fatalf("音频标签没写入：album=%q artist=%q", info.Album, info.AlbumArtist)
	}

	// 专辑名变了，album_id 会按扫描口径重算；元数据必须迁到新 id 上。
	newID := core.Str(first["album_id"])
	if newID == "" || newID == "alb-old" {
		t.Fatalf("专辑名变化后 album_id 应按新标签重算：%q", newID)
	}
	metas := albummeta.LoadAlbumMeta()
	meta, ok := metas[newID]
	if !ok || meta.Name != "改后专辑" {
		t.Fatalf("新 album_id 下应写入专辑元数据：%v", metas[newID])
	}
	if _, ok := metas["alb-meta"]; ok {
		t.Fatalf("旧 id 已无曲目归属，元数据应被清理：%v", metas["alb-meta"])
	}
}

// 预检（dry_run）只校验、报将改数量，不能写音频标签、曲库索引或专辑元数据。
func TestAlbumMetaEditDryRunDoesNotWrite(t *testing.T) {
	albumDir, ids := tagEditFixture(t, "alb-meta-dry")
	audioPath := filepath.Join(albumDir, "01 第一首.wav")
	before, err := os.ReadFile(audioPath)
	if err != nil {
		t.Fatalf("读音频失败：%v", err)
	}

	rec := serveAdmin(t, http.MethodPost, "/api/album/meta/edit", postJSONBody(t, map[string]any{
		"album_id": "alb-meta-dry", "album_name": "预览专辑", "album_artist": "预览艺人", "dry_run": true,
	}))
	if rec.Code != http.StatusOK {
		t.Fatalf("应 200，实际 %d：%s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	if core.NumOr(body["changed"], -1) != 2 || len(body["failed"].([]interface{})) != 0 {
		t.Fatalf("预检应报告两首将被修改：%v", body)
	}
	if d, _ := body["dry_run"].(bool); !d {
		t.Fatalf("响应应标明 dry_run=true：%v", body)
	}

	first := httpTestTrackObj(ids[0])
	if core.Str(first["album"]) != "旧专辑" || core.Str(first["album_id"]) != "alb-meta-dry" {
		t.Fatalf("预检不应改动曲库记录：%v", first)
	}
	after, err := os.ReadFile(audioPath)
	if err != nil {
		t.Fatalf("读音频失败：%v", err)
	}
	if string(before) != string(after) {
		t.Fatal("预检不应改写音频文件")
	}
	// 专辑元数据跨用例共享，不能要求整张 map 为空：只确认没有写入本用例的预览专辑。
	for k, meta := range albummeta.LoadAlbumMeta() {
		if meta.Name == "预览专辑" {
			t.Fatalf("预检不应写入专辑元数据：%s=%v", k, meta)
		}
		if k == "alb-meta-dry" {
			t.Fatalf("预检不应改动旧专辑元数据：%v", meta)
		}
	}
}

func TestAlbumMetaEditRejections(t *testing.T) {
	tagEditFixture(t, "alb-meta-reject")

	cases := []struct {
		name string
		body map[string]any
		want int
		code string
	}{
		{"缺 album_id", map[string]any{"album_name": "x"}, http.StatusBadRequest, "missing_album_id"},
		{"专辑不存在", map[string]any{"album_id": "nope", "album_name": "x"}, http.StatusNotFound, "album_not_found_or_empty"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rec := serveAdmin(t, http.MethodPost, "/api/album/meta/edit", postJSONBody(t, c.body))
			if rec.Code != c.want {
				t.Fatalf("应 %d，实际 %d：%s", c.want, rec.Code, rec.Body.String())
			}
			if got := decodeErrCode(t, rec); got != c.code {
				t.Fatalf("code=%q，应为 %q", got, c.code)
			}
		})
	}

	long := make([]rune, 201)
	for i := range long {
		long[i] = '专'
	}
	rec := serveAdmin(t, http.MethodPost, "/api/album/meta/edit", postJSONBody(t, map[string]any{
		"album_id": "alb-meta-reject", "album_name": string(long),
	}))
	if rec.Code != http.StatusBadRequest || decodeErrCode(t, rec) != "album_meta_too_long" {
		t.Fatalf("超长专辑名应 400，实际 %d：%s", rec.Code, rec.Body.String())
	}
}

// 整张编辑里单首失败必须逐首报错：不支持写标签 / 路径为空各算一条失败，
// 成功的那首照常写盘，批次不能因为两首坏曲目整批静默成功。
func TestAlbumMetaEditReportsPerTrackFailures(t *testing.T) {
	_, ids := tagEditFixture(t, "alb-meta-fail")
	unsupported := httpTestTrackObj(ids[0])
	unsupported["tag_writable"] = false
	emptyPath := httpTestTrackObj(ids[1])
	emptyPath["path"] = ""
	if err := saveHTTPTestTracks([]map[string]any{unsupported, emptyPath}, nil); err != nil {
		t.Fatal(err)
	}

	rec := serveAdmin(t, http.MethodPost, "/api/album/meta/edit", postJSONBody(t, map[string]any{
		"album_id": "alb-meta-fail", "album_name": "改后专辑",
	}))
	if rec.Code != http.StatusOK {
		t.Fatalf("应 200，实际 %d：%s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	failed, _ := body["failed"].([]interface{})
	items, _ := body["error_items"].([]interface{})
	if len(failed) != 2 || len(items) != 2 {
		t.Fatalf("两首坏曲目都应计入失败：%v", body)
	}
	codes := map[string]bool{}
	for _, x := range items {
		m, _ := x.(map[string]interface{})
		codes[core.Str(m["error_code"])] = true
	}
	for _, want := range []string{"tags_unsupported_format", "path_empty"} {
		if !codes[want] {
			t.Fatalf("缺少错误码 %q：%v", want, codes)
		}
	}
}

// 单曲级覆盖改标题/音轨号：只改提交的那首，未提交的那首保持原样（skipped），
// 不涉及专辑名/专辑艺人时不算专辑字段变化。
func TestAlbumMetaEditAppliesTrackOverrides(t *testing.T) {
	albumDir, ids := tagEditFixture(t, "alb-meta-ov")
	rec := serveAdmin(t, http.MethodPost, "/api/album/meta/edit", postJSONBody(t, map[string]any{
		"album_id": "alb-meta-ov",
		"tracks": []map[string]any{
			{"id": ids[0], "title": "新曲名", "track_no": "9"},
		},
	}))
	if rec.Code != http.StatusOK {
		t.Fatalf("应 200，实际 %d：%s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	if core.NumOr(body["changed"], -1) != 1 {
		t.Fatalf("只有被覆盖的那首算改动：%v", body)
	}
	got := httpTestTrackObj(ids[0])
	if core.Str(got["title"]) != "新曲名" || core.Str(got["track_no"]) != "009" {
		t.Fatalf("曲库字段没回填：%v", got)
	}
	info, err := media.ReadAudio(filepath.Join(albumDir, "01 第一首.wav"))
	if err != nil {
		t.Fatalf("读音频失败：%v", err)
	}
	if info.Title != "新曲名" || info.Track != "9" {
		t.Fatalf("音频标签没写入：title=%q track=%q", info.Title, info.Track)
	}
	// 未提交覆盖的那首不该被改写。
	if other := httpTestTrackObj(ids[1]); core.Str(other["title"]) != "02 第二首" {
		t.Fatalf("未覆盖的曲目被误改：%v", other)
	}
}

// 批量改标签带真实封面：写内嵌封面 + 落封面缓存 + pin 后解锁。
// 走通 tagEditWriteCover 的成功路径与 tagPins.add/release 的非空分支。
func TestTracksTagsEditWritesCoverAndArtist(t *testing.T) {
	albumDir, ids := tagEditFixture(t, "alb-tags-cover")
	rec := serveAdmin(t, http.MethodPost, "/api/tracks/tags/edit", postJSONBody(t, map[string]any{
		"dir": albumDir, "artist": "新歌手", "cover_data": coverPNGDataURL(t),
	}))
	if rec.Code != http.StatusOK {
		t.Fatalf("应 200，实际 %d：%s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	if core.NumOr(body["changed"], -1) != 2 || len(body["failed"].([]interface{})) != 0 {
		t.Fatalf("两首都应写入成功：%v", body)
	}
	for _, id := range ids {
		got := httpTestTrackObj(id)
		if core.Str(got["artist"]) != "新歌手" || core.Str(got["artist_main"]) != "新歌手" {
			t.Fatalf("演唱者字段没回填：%v", got)
		}
		cachePath := core.Str(got["cover_embedded_path"])
		if cachePath == "" || core.Str(got["cover_hash"]) == "" {
			t.Fatalf("封面缓存路径/哈希没回填：%v", got)
		}
		if st, err := os.Stat(cachePath); err != nil || st.Size() == 0 {
			t.Fatalf("封面缓存文件应已落盘：%v err=%v", cachePath, err)
		}
	}
	// 内嵌封面真的写进了音频文件。
	info, err := media.ReadAudio(filepath.Join(albumDir, "01 第一首.wav"))
	if err != nil {
		t.Fatalf("读音频失败：%v", err)
	}
	if len(info.Cover) == 0 {
		t.Fatal("音频里应写入内嵌封面")
	}
}

// 非法封面数据在入口就要拒收：非法 base64 与非图片各自回 400，
// 绝不能把坏字节当封面写进音频。
func TestTracksTagsEditRejectsBadCover(t *testing.T) {
	albumDir, _ := tagEditFixture(t, "alb-tags-bad-cover")
	cases := []struct {
		name string
		raw  string
		code string
	}{
		{"非法 base64", "data:image/png;base64,@@@", "cover_invalid_base64"},
		{"非图片", "data:image/png;base64,dGhpcyBpcyBub3QgYSBjb3ZlciE=", "cover_unrecognized"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rec := serveAdmin(t, http.MethodPost, "/api/tracks/tags/edit", postJSONBody(t, map[string]any{
				"dir": albumDir, "album_name": "新专辑", "cover_data": c.raw,
			}))
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("应 400，实际 %d：%s", rec.Code, rec.Body.String())
			}
			if got := decodeErrCode(t, rec); got != c.code {
				t.Fatalf("code=%q，应为 %q", got, c.code)
			}
		})
	}
}

// 写盘失败（路径指向目录）必须报 tag_write_failed 而不是静默成功，
// 且失败曲目不能进曲库索引。
func TestTracksTagsEditReportsWriteFailure(t *testing.T) {
	albumDir, ids := tagEditFixture(t, "alb-tags-write-fail")
	broken := httpTestTrackObj(ids[0])
	broken["path"] = albumDir // 指向目录，media 写在打开阶段就会失败
	if err := saveHTTPTestTracks([]map[string]any{broken}, nil); err != nil {
		t.Fatal(err)
	}
	rec := serveAdmin(t, http.MethodPost, "/api/tracks/tags/edit", postJSONBody(t, map[string]any{
		"dir": albumDir, "album_name": "改后专辑",
	}))
	if rec.Code != http.StatusOK {
		t.Fatalf("应 200（失败逐首记账），实际 %d：%s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	items, _ := body["error_items"].([]interface{})
	if len(items) != 1 {
		t.Fatalf("写盘失败的那首应计入失败：%v", body)
	}
	item, _ := items[0].(map[string]interface{})
	if core.Str(item["error_code"]) != "tag_write_failed" {
		t.Fatalf("错误码不对：%v", item)
	}
	if got := core.Str(httpTestTrackObj(ids[0])["album"]); got != "旧专辑" {
		t.Fatalf("失败的曲目不该改曲库：%q", got)
	}
}

// 专辑标签预览：按 album_id 取曲目与槽位建议，空专辑与缺参分别报错。
func TestAlbumTagPreviewReadsTracks(t *testing.T) {
	_, _ = tagEditFixture(t, "alb-preview")

	rec := serveAdmin(t, http.MethodGet, "/api/album/tag/preview?album_id=alb-preview", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("应 200，实际 %d：%s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	tracks, _ := body["tracks"].([]interface{})
	if len(tracks) != 2 {
		t.Fatalf("应列出两条曲目：%v", body)
	}
	album, _ := body["album"].(map[string]any)
	if album == nil || core.Str(album["name"]) == "" {
		t.Fatalf("应带专辑名：%v", body["album"])
	}

	if rec := serveAdmin(t, http.MethodGet, "/api/album/tag/preview", ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("缺 album_id 应 400，实际 %d", rec.Code)
	}
	if rec := serveAdmin(t, http.MethodGet, "/api/album/tag/preview?album_id=nope", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("空专辑应 404，实际 %d", rec.Code)
	}
}

func TestAlbumTagPreviewFiltersByUserACL(t *testing.T) {
	_, ids := tagEditFixture(t, "alb-preview-acl")
	allowedPath := core.Str(httpTestTrackObj(ids[0])["path"])
	if allowedPath == "" {
		t.Fatal("fixture 曲目缺少路径")
	}
	oldAvail, oldCheck, oldShared, oldEnv := trimAPIAvailable, checkUserACL, getSharedFolders, authorizedPathEnv
	trimAPIAvailable = func() bool { return true }
	getSharedFolders = func(context.Context) ([]string, error) { return nil, nil }
	authorizedPathEnv = func() []string { return nil }
	allowSet := map[string]bool{}
	if abs, err := filepath.Abs(allowedPath); err == nil {
		allowSet[strings.ToLower(filepath.Clean(abs))] = true
	}
	if real, err := pathguard.ResolveSymlinks(allowedPath); err == nil {
		allowSet[strings.ToLower(filepath.Clean(real))] = true
	}
	checkUserACL = func(_ context.Context, uid int, paths []string) ([]trimapi.ACL, error) {
		p := strings.ToLower(filepath.Clean(paths[0]))
		return []trimapi.ACL{{Path: paths[0], Readable: allowSet[p]}}, nil
	}
	resetACLGate(t)
	t.Cleanup(func() {
		trimAPIAvailable, checkUserACL, getSharedFolders, authorizedPathEnv = oldAvail, oldCheck, oldShared, oldEnv
		resetACLGate(t)
	})

	req := httptest.NewRequest(http.MethodGet, "/api/album/tag/preview?album_id=alb-preview-acl", nil)
	req = req.WithContext(context.WithValue(req.Context(), gatewayCtxKey{}, true))
	req.Header.Set("X-Trim-Userid", "1001")
	rec := httptest.NewRecorder()
	Handler(fstest.MapFS{}).ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("应 200，实际 %d：%s", rec.Code, rec.Body.String())
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	tracks, _ := body["tracks"].([]any)
	if len(tracks) != 1 {
		t.Fatalf("无权曲目必须被过滤，实际 tracks=%v", tracks)
	}
	item, _ := tracks[0].(map[string]any)
	if core.Str(item["id"]) != ids[0] {
		t.Fatalf("只应保留有权曲目 %s，实际 %v", ids[0], item)
	}
}
