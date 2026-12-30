package httpapi

// 专辑编辑里「元数据该落到哪个 album_id」和「锁定/兜底怎么处理」的纯逻辑。
// 这几步决定裂卡后新卡的名称、艺人、tag_locked 状态，写错就会出现裸 id 卡或丢锁。

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/app"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
	"github.com/fanyan1026/MusicLibDoc/internal/model/state"
)

func TestAlbumMetaTargetIDPicksLargestAndStable(t *testing.T) {
	recs := codec.TracksFromObj([]map[string]any{
		{"album_id": "a", "title": "1"},
		{"album_id": "b", "title": "2"},
		{"album_id": "b", "title": "3"},
		{"album_id": "c", "title": "4"},
		{"album_id": "c", "title": "5"},
	})
	// b 与 c 都是 2 首：数量相同按 id 字典序，取 b，保证裂成两等份时结果确定。
	if got := app.New().Tracks.AlbumMetaTargetID(recs, "a"); got != "b" {
		t.Fatalf("应取数量最多且 id 最小的 b，实际 %q", got)
	}
	// 明显多数的一侧优先。
	recs = append(recs, codec.TrackFromObj(map[string]any{"album_id": "c", "title": "6"}))
	if got := app.New().Tracks.AlbumMetaTargetID(recs, "a"); got != "c" {
		t.Fatalf("c 有 3 首应成为主目标，实际 %q", got)
	}
	// 没有任何新 id 时退回原 albumID，不能返回空串。
	if got := app.New().Tracks.AlbumMetaTargetID(nil, "old-id"); got != "old-id" {
		t.Fatalf("没有曲目时应回退原 albumID，实际 %q", got)
	}
}

func TestAlbumMetaSaveOptionsExtractsBoolOnly(t *testing.T) {
	if opts := albumMetaSaveOptions(map[string]any{}); opts.TagLocked != nil {
		t.Fatalf("缺省不应带锁参数：%#v", opts)
	}
	if opts := albumMetaSaveOptions(map[string]any{"tag_locked": "true"}); opts.TagLocked != nil {
		t.Fatalf("非布尔值不应当成锁参数：%#v", opts)
	}
	opts := albumMetaSaveOptions(map[string]any{"tag_locked": true})
	if opts.TagLocked == nil || !*opts.TagLocked {
		t.Fatalf("布尔值应透传：%#v", opts)
	}
}

func TestAlbumNameInputFromBody(t *testing.T) {
	songs := []interface{}{map[string]any{"title": "晴天"}}
	in := albumNameInputFromBody(RequestBody{
		"name": "晴天", "artist": "周杰伦", "source": "netease",
		"album_meta_id": "100", "id": "42", "year": 2003,
		"tracks_total": 1, "score": 0.0, "title_rate": 88.5, "songs": songs,
	})
	if in.PlatformID != "100" || in.Year != 2003 || in.TracksTotal != 1 || in.TitleRate != 88.5 {
		t.Fatalf("基础字段解析错误：%+v", in)
	}
	if in.Score == nil || *in.Score != 0 {
		t.Fatalf("显式 score=0 应保留：%v", in.Score)
	}
	if len(in.Songs) != 1 || in.Songs[0].(map[string]any)["title"] != "晴天" {
		t.Fatalf("songs 应原样透传：%v", in.Songs)
	}

	fallback := albumNameInputFromBody(RequestBody{"id": "42", "score": "100"})
	if fallback.PlatformID != "42" {
		t.Fatalf("album_meta_id 缺失时应回退 id：%+v", fallback)
	}
	if fallback.Score == nil || *fallback.Score != 100 {
		t.Fatalf("非法 score 应按旧 NumOr 语义回退 100：%v", fallback.Score)
	}
}

func TestApplyAlbumTagLockStates(t *testing.T) {
	meta := model.Album{}
	if albumTagLockFromTestBody(&meta, map[string]any{}) {
		t.Fatal("没传 tag_locked 时不该改动")
	}
	if albumTagLockFromTestBody(&meta, map[string]any{"tag_locked": "true"}) {
		t.Fatal("非布尔值不该被当成锁定")
	}
	if !albumTagLockFromTestBody(&meta, map[string]any{"tag_locked": true}) || !meta.TagLocked {
		t.Fatalf("true 应加锁：%+v", meta)
	}
	if !albumTagLockFromTestBody(&meta, map[string]any{"tag_locked": false}) {
		t.Fatal("已有锁时传 false 应解锁并算改动")
	}
	if _, ok := codec.Obj(meta)["tag_locked"]; ok {
		t.Fatalf("解锁后不该残留 tag_locked：%+v", meta)
	}
	// 本来就没锁、又传 false：不算改动，避免凭空写一条 meta。
	if albumTagLockFromTestBody(&meta, map[string]any{"tag_locked": false}) {
		t.Fatal("没有锁时传 false 不该算改动")
	}
}

func TestApplyOverrideMetaFallbackFillsNameAndArtist(t *testing.T) {
	meta := model.Album{PlatformID: "keep"}
	req := app.AlbumMetaEditRequest{} // body 级参数为空，只有单曲 override 改了专辑名/艺人
	res := app.AlbumMetaEditResult{
		Recs: []model.Track{
			{AlbumID: "new", Display: state.Display{AlbumName: "新专辑"}, AlbumArtist: "新艺人"},
			{AlbumID: "other", Display: state.Display{AlbumName: "别的专辑"}},
		},
		OvAlbumChanged:  true,
		OvArtistChanged: true,
	}
	app.New().Tracks.ApplyOverrideMetaFallback(&meta, req, res, "new")
	if meta.Name != "新专辑" || meta.Artist != "新艺人" {
		t.Fatalf("新卡应补上名称与艺人：%+v", meta)
	}
	if meta.PlatformID != "keep" {
		t.Fatalf("原有字段不能被覆盖：%+v", meta)
	}

	// body 级已给了名称时，不该被单曲展示值反覆盖。
	meta = model.Album{}
	req = app.AlbumMetaEditRequest{AlbumName: "手填专辑", AlbumArtist: "手填艺人"}
	app.New().Tracks.ApplyOverrideMetaFallback(&meta, req, res, "new")
	if meta.Name != "" {
		t.Fatalf("body 已有专辑名时不该兜底覆盖：%+v", meta)
	}
	if meta.Artist != "" {
		t.Fatalf("body 已有专辑艺人时不该兜底覆盖：%+v", meta)
	}

	// 目标专辑里没有匹配置信字段时保持空，不能把别的卡名字混进来。
	meta = model.Album{}
	app.New().Tracks.ApplyOverrideMetaFallback(&meta, app.AlbumMetaEditRequest{}, app.AlbumMetaEditResult{
		Recs:           []model.Track{{AlbumID: "new"}},
		OvAlbumChanged: true,
	}, "new")
	if meta.Name != "" {
		t.Fatalf("目标卡没有 album_name 时不该写入：%+v", meta)
	}
}

// albumTagLockFromTestBody 复现 HTTP 解码层对 tag_locked 的类型约定：只接受布尔值。
func albumTagLockFromTestBody(meta *model.Album, body map[string]any) bool {
	locked, ok := body["tag_locked"].(bool)
	if !ok {
		return app.New().Tracks.ApplyAlbumTagLock(meta, nil)
	}
	return app.New().Tracks.ApplyAlbumTagLock(meta, &locked)
}
