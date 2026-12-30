package app

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/media"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func TestAlbumMetaUpdatesAndTarget(t *testing.T) {
	track := map[string]any{"id": "t1", "album": "旧专辑", "album_artist_tag": "旧艺人",
		"title": "旧标题", "artist": "旧歌手", "track_no": "1"}
	req := AlbumMetaEditRequest{AlbumName: "新专辑", AlbumArtist: "新艺人"}
	updates, cover, ovAlbum, ovArtist, fail := albumMetaUpdates(codec.TrackFromObj(track), AlbumTrackOverride{}, false, req)
	if fail != nil || len(cover) != 0 || ovAlbum || ovArtist {
		t.Fatalf("整张更新不应有覆盖标记：%v %v %v %v", cover, ovAlbum, ovArtist, fail)
	}
	if updates["album"] != "新专辑" || updates["album_artist"] != "新艺人" {
		t.Fatalf("整张更新不对：%v", updates)
	}
	ov := AlbumTrackOverride{Title: "新标题", Artist: "新歌手", Album: "覆盖专辑",
		AlbumArtist: "覆盖艺人", TrackNo: "02"}
	updates, _, ovAlbum, ovArtist, fail = albumMetaUpdates(codec.TrackFromObj(track), ov, true, AlbumMetaEditRequest{})
	if fail != nil || !ovAlbum || !ovArtist {
		t.Fatalf("单曲覆盖标记不对：%v %v %v", ovAlbum, ovArtist, fail)
	}
	for k, v := range map[string]string{"title": "新标题", "artist": "新歌手", "album": "覆盖专辑", "album_artist": "覆盖艺人", "track": "02"} {
		if updates[k] != v {
			t.Fatalf("updates[%s]=%q，期望 %q（%v）", k, updates[k], v, updates)
		}
	}
	recs := codec.TracksFromObj([]map[string]any{{"album_id": "a"}, {"album_id": "b"}, {"album_id": "b"}})
	if got := albumMetaTargetID(recs, "a"); got != "b" {
		t.Fatalf("albumMetaTargetID=%q，期望 b", got)
	}
	if got := albumMetaTargetID(nil, "old"); got != "old" {
		t.Fatalf("空集合应保留旧 id：%q", got)
	}
	if got := firstFieldForAlbum(recs, "a", "album_name"); got != "" {
		t.Fatalf("没有字段时应为空：%q", got)
	}
}

func TestAlbumMetaLockAndFallback(t *testing.T) {
	meta := model.Album{}
	if applyAlbumTagLock(&meta, nil) {
		t.Fatal("缺省不应改 meta")
	}
	locked := true
	if !applyAlbumTagLock(&meta, &locked) || !meta.TagLocked {
		t.Fatalf("加锁失败：%+v", meta)
	}
	locked = false
	if !applyAlbumTagLock(&meta, &locked) || meta.TagLocked {
		t.Fatal("解锁应报告变化并清除锁")
	}
	if _, had := codec.Obj(meta)["tag_locked"]; had {
		t.Fatalf("解锁后仍有 tag_locked：%v", codec.Obj(meta))
	}
	res := AlbumMetaEditResult{Recs: codec.TracksFromObj([]map[string]any{{"album_id": "new", "album_name": "新名", "album_artist": "新艺人"}}),
		OvAlbumChanged: true, OvArtistChanged: true}
	meta = model.Album{}
	applyOverrideMetaFallback(&meta, AlbumMetaEditRequest{}, res, "new")
	if meta.Name != "新名" || meta.Artist != "新艺人" {
		t.Fatalf("override 兜底不对：%+v", meta)
	}
}

func TestDecodeCoverRawAndAlbumMetaOne(t *testing.T) {
	if b, fail := decodeCoverRaw(""); b != nil || fail != nil {
		t.Fatalf("空封面应返回 nil,nil：%v %v", b, fail)
	}
	if _, fail := decodeCoverRaw("不是 base64"); fail == nil || fail.Code != "cover_invalid_base64" {
		t.Fatalf("非法 base64 应失败：%#v", fail)
	}
	if _, fail := decodeCoverRaw("data:image/jpeg;base64,"); fail == nil || fail.Code != "cover_empty" {
		t.Fatalf("空图应失败：%#v", fail)
	}
	if _, fail := decodeCoverRaw("data:image/jpeg;base64," + strings.Repeat("A", 16)); fail == nil {
		t.Fatalf("无效图应失败：%#v", fail)
	}
	out := albumMetaOne(codec.TrackFromObj(map[string]any{"id": "t1"}), AlbumMetaEditRequest{})
	if !out.Skipped || out.Fail != nil {
		t.Fatalf("无改动应 skip：%#v", out)
	}
	out = albumMetaOne(codec.TrackFromObj(map[string]any{"id": "t1", "tag_writable": false}),
		AlbumMetaEditRequest{Overrides: map[string]AlbumTrackOverride{"t1": {Title: "新"}}})
	if out.Fail == nil || out.Fail.Code != "tags_unsupported_format" {
		t.Fatalf("不可写应失败：%#v", out)
	}
}

func TestAlbumMetaResultCollect(t *testing.T) {
	res := newAlbumMetaEditResult(1)
	var pins TagPins
	called := false
	res.CollectOne(codec.TrackFromObj(map[string]any{"id": "t1"}),
		AlbumMetaOneOut{Rec: codec.TrackFromObj(map[string]any{"id": "t1"}), Pin: func() { called = true }, TagsChanged: true}, &pins)
	if !res.TagsChanged || len(res.Recs) != 1 || len(res.Bases) != 1 {
		t.Fatalf("成功结果记账不对：%#v", res)
	}
	pins.Release()
	if !called {
		t.Fatal("pin 未执行")
	}
	res.CollectOne(codec.TrackFromObj(map[string]any{"name": "坏"}), AlbumMetaOneOut{Fail: &TagEditFail{Code: "x", Msg: "失败"}}, &pins)
	if len(res.Failed) != 1 || len(res.FailedItems) != 1 {
		t.Fatalf("失败记账不对：%#v", res)
	}
}

// panic 路径必须释放已收集的封面 pin；正常路径仍由调用方 ReleasePins。
func TestApplyAlbumMetaEditsReleasesPinsOnPanic(t *testing.T) {
	released := 0
	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("应继续向上抛 panic")
			}
		}()
		calls := 0
		_ = applyAlbumMetaEdits([]model.Track{codec.TrackFromObj(map[string]any{"id": "t1"}), codec.TrackFromObj(map[string]any{"id": "t2"})},
			func(t model.Track) AlbumMetaOneOut {
				calls++
				if calls == 1 {
					return AlbumMetaOneOut{Rec: t, Pin: func() { released++ }}
				}
				panic("boom")
			})
	}()
	if released != 1 {
		t.Fatalf("panic 时应释放已收集的 pin，实际释放 %d 次", released)
	}

	released = 0
	res := applyAlbumMetaEdits([]model.Track{codec.TrackFromObj(map[string]any{"id": "t1"})},
		func(t model.Track) AlbumMetaOneOut {
			return AlbumMetaOneOut{Rec: t, Pin: func() { released++ }}
		})
	if released != 0 {
		t.Fatal("正常路径返回时不应提前释放 pin")
	}
	res.ReleasePins()
	if released != 1 {
		t.Fatalf("调用方释放后 pin 应执行一次，实际 %d", released)
	}
}

func TestAlbumMetaOneCoverCacheFailureLeavesAudioUntouched(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	music := t.TempDir()
	if err := store.UpdateConfig(func(cfg store.Obj) error {
		cfg["music_dirs"] = []any{music}
		return nil
	}); err != nil {
		t.Fatalf("保存测试配置失败：%v", err)
	}
	audio := filepath.Join(music, "a.flac")
	writeTestFLAC(t, audio)
	before, err := os.ReadFile(audio)
	if err != nil {
		t.Fatal(err)
	}
	// 用一个普通文件占住封面缓存目录路径，让封面缓存写入必定失败。
	coverDir := media.CoverStoreDir()
	if err := os.MkdirAll(filepath.Dir(coverDir), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(coverDir, []byte("block"), 0o644); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 8, 8)), &jpeg.Options{Quality: 80}); err != nil {
		t.Fatal(err)
	}
	track := codec.TrackFromObj(map[string]any{
		"id": "t1", "path": audio, "tag_writable": true, "title": "旧标题", "album": "旧专辑",
	})
	out := albumMetaOne(track, AlbumMetaEditRequest{
		AlbumName: "新专辑",
		Overrides: map[string]AlbumTrackOverride{"t1": {
			Title: "新标题", CoverData: base64.StdEncoding.EncodeToString(buf.Bytes()),
		}},
	})
	if out.Pin != nil {
		out.Pin()
		t.Fatal("缓存写入失败时不应返回 pin")
	}
	if out.Fail == nil || out.Fail.Code != "cover_cache_write_failed" {
		t.Fatalf("应报告封面缓存写入失败：%#v", out)
	}
	after, err := os.ReadFile(audio)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("封面缓存写入失败时音频文件不应被修改")
	}
}

func TestApplyAlbumMetaEditsStopsWhenLeaseLost(t *testing.T) {
	tracks := codec.TracksFromObj([]map[string]any{{"id": "t1"}, {"id": "t2"}, {"id": "t3"}})
	calls, aliveCalls := 0, 0
	res := applyAlbumMetaEdits(tracks, func(t model.Track) AlbumMetaOneOut {
		calls++
		return AlbumMetaOneOut{Rec: t}
	}, func() bool {
		aliveCalls++
		return aliveCalls <= 2
	})
	if !res.Canceled || len(res.Recs) != 2 || res.Skipped != 1 || calls != 2 || aliveCalls != 3 {
		t.Fatalf("租约失效后应停止写盘：canceled=%v recs=%d skipped=%d calls=%d aliveCalls=%d",
			res.Canceled, len(res.Recs), res.Skipped, calls, aliveCalls)
	}
}
