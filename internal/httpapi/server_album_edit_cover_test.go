package httpapi

// 两个「一按就改音频标签」的写接口：/api/tracks/tags/edit 按目录批量改
// 专辑名/专辑艺人/演唱者，/api/album/meta/edit 按 album_id 整张改元数据。
// 以前整段 0%：预检不写盘、无改动跳过、不可写格式计入失败、写完之后
// 曲库与磁盘一致，这几条都属于「错了就把用户文件改坏」的路径。

import (
	"bytes"
	"encoding/binary"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/albummeta"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
	"github.com/fanyan1026/MusicLibDoc/internal/media"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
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
	albumDir = filepath.Join(root, "歌手", "专辑")
	if err := os.MkdirAll(albumDir, 0o755); err != nil {
		t.Fatal(err)
	}
	var recs []core.Obj
	for i, name := range []string{"01 第一首", "02 第二首"} {
		path := filepath.Join(albumDir, name+".wav")
		if err := os.WriteFile(path, minimalWAVBytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		rec := core.Obj{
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
	if err := jobs.SaveTrackBatch(recs, nil); err != nil {
		t.Fatalf("造曲库失败：%v", err)
	}
	// 内存曲库跨用例共享：不把这几条删掉，后面的地区识别等任务会在它们身上
	// 发起网络查询，把别人的用例拖到超时。
	t.Cleanup(func() {
		_ = store.UpdateTracks(func(tracks core.Obj) {
			for _, id := range ids {
				delete(tracks, id)
			}
		})
	})
	return albumDir, ids
}

// 按目录批量改专辑名：预检不写盘，实写要同时改音频标签与曲库，重复提交不重复写。
func TestTracksTagsEditDryRunThenWrite(t *testing.T) {
	albumDir, ids := tagEditFixture(t, "alb-tags-dry")
	audio := filepath.Join(albumDir, "01 第一首.wav")

	rec := serveAdmin(t, http.MethodPost, "/api/tracks/tags/edit", postJSONBody(t, core.Obj{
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
	if core.Str(jobs.TrackByID(ids[0])["album"]) != "旧专辑" {
		t.Fatal("预检不该改曲库")
	}

	rec = serveAdmin(t, http.MethodPost, "/api/tracks/tags/edit", postJSONBody(t, core.Obj{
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
		if got := core.Str(jobs.TrackByID(id)["album"]); got != "新专辑" {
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
	rec = serveAdmin(t, http.MethodPost, "/api/tracks/tags/edit", postJSONBody(t, core.Obj{
		"dir": albumDir, "album_name": "新专辑", "dry_run": false,
	}))
	if body := decodeBody(t, rec); core.NumOr(body["changed"], -1) != 0 {
		t.Fatalf("无改动时不该计改动：%v", body)
	}
}

// 批量改标签的拒绝路径与「不可写格式计入失败」。
func TestTracksTagsEditRejectionsAndFailures(t *testing.T) {
	albumDir, ids := tagEditFixture(t, "alb-tags-reject")

	cases := []struct {
		name string
		body core.Obj
		want int
		code string
	}{
		{"缺目录", core.Obj{"album_name": "x"}, http.StatusBadRequest, "missing_dir_path"},
		{"什么都没给", core.Obj{"dir": albumDir}, http.StatusBadRequest, "album_meta_empty"},
		{"目录不在曲库", core.Obj{"dir": t.TempDir(), "album_name": "x"}, http.StatusNotFound, "directory_empty"},
		{"勾选曲目不在目录下", core.Obj{"dir": albumDir, "album_name": "x", "ids": []string{"nope"}},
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
	rec := jobs.TrackByID(ids[0])
	rec["tag_writable"] = false
	if err := jobs.SaveTrackBatch([]core.Obj{rec}, nil); err != nil {
		t.Fatal(err)
	}
	resp := serveAdmin(t, http.MethodPost, "/api/tracks/tags/edit", postJSONBody(t, core.Obj{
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

	rec := serveAdmin(t, http.MethodPost, "/api/album/meta/edit", postJSONBody(t, core.Obj{
		"album_id": "alb-meta", "album_name": "改后专辑", "album_artist": "改后艺人",
	}))
	if rec.Code != http.StatusOK {
		t.Fatalf("应 200，实际 %d：%s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	if core.NumOr(body["changed"], -1) != 2 || len(body["failed"].([]interface{})) != 0 {
		t.Fatalf("两首都应成功：%v", body)
	}

	first := jobs.TrackByID(ids[0])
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
	meta, _ := metas[newID].(core.Obj)
	if meta == nil || core.Str(meta["name"]) != "改后专辑" {
		t.Fatalf("新 album_id 下应写入专辑元数据：%v", metas[newID])
	}
	if _, ok := metas["alb-meta"]; ok {
		t.Fatalf("旧 id 已无曲目归属，元数据应被清理：%v", metas["alb-meta"])
	}
}

func TestAlbumMetaEditRejections(t *testing.T) {
	tagEditFixture(t, "alb-meta-reject")

	cases := []struct {
		name string
		body core.Obj
		want int
		code string
	}{
		{"缺 album_id", core.Obj{"album_name": "x"}, http.StatusBadRequest, "missing_album_id"},
		{"专辑不存在", core.Obj{"album_id": "nope", "album_name": "x"}, http.StatusNotFound, "album_not_found_or_empty"},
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
	rec := serveAdmin(t, http.MethodPost, "/api/album/meta/edit", postJSONBody(t, core.Obj{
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
	unsupported := jobs.TrackByID(ids[0])
	unsupported["tag_writable"] = false
	emptyPath := jobs.TrackByID(ids[1])
	emptyPath["path"] = ""
	if err := jobs.SaveTrackBatch([]core.Obj{unsupported, emptyPath}, nil); err != nil {
		t.Fatal(err)
	}

	rec := serveAdmin(t, http.MethodPost, "/api/album/meta/edit", postJSONBody(t, core.Obj{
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
	rec := serveAdmin(t, http.MethodPost, "/api/album/meta/edit", postJSONBody(t, core.Obj{
		"album_id": "alb-meta-ov",
		"tracks": []core.Obj{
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
	got := jobs.TrackByID(ids[0])
	if core.Str(got["title"]) != "新曲名" || core.Str(got["track_no"]) != "9" {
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
	if other := jobs.TrackByID(ids[1]); core.Str(other["title"]) != "02 第二首" {
		t.Fatalf("未覆盖的曲目被误改：%v", other)
	}
}

// 批量改标签带真实封面：写内嵌封面 + 落封面缓存 + pin 后解锁。
// 走通 tagEditWriteCover 的成功路径与 tagPins.add/release 的非空分支。
func TestTracksTagsEditWritesCoverAndArtist(t *testing.T) {
	albumDir, ids := tagEditFixture(t, "alb-tags-cover")
	rec := serveAdmin(t, http.MethodPost, "/api/tracks/tags/edit", postJSONBody(t, core.Obj{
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
		got := jobs.TrackByID(id)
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
			rec := serveAdmin(t, http.MethodPost, "/api/tracks/tags/edit", postJSONBody(t, core.Obj{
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
	broken := jobs.TrackByID(ids[0])
	broken["path"] = albumDir // 指向目录，media 写在打开阶段就会失败
	if err := jobs.SaveTrackBatch([]core.Obj{broken}, nil); err != nil {
		t.Fatal(err)
	}
	rec := serveAdmin(t, http.MethodPost, "/api/tracks/tags/edit", postJSONBody(t, core.Obj{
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
	if got := core.Str(jobs.TrackByID(ids[0])["album"]); got != "旧专辑" {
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
	album, _ := body["album"].(core.Obj)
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
