package httpapi

// 专辑编辑里两块纯逻辑：改动汇总（albumMetaUpdates）和封面解码（decodeCoverRaw）。
// 这两处只碰入参与返回值，不经过 HTTP 层，适合直接测边界：只记真变化、override 才生效、
// 封面超限/非法 base64 必须被拒。

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/app"
	"github.com/fanyan1026/MusicLibDoc/internal/media"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

func coverPNGDataURL(t *testing.T) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	for x := 0; x < 4; x++ {
		for y := 0; y < 4; y++ {
			img.Set(x, y, color.RGBA{R: 200, G: 80, B: 40, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("构造测试 PNG 失败：%v", err)
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
}

func TestAlbumMetaUpdatesOnlyRecordsRealChanges(t *testing.T) {
	track := model.Track{
		Album:       "旧专辑",
		AlbumArtist: "旧艺人",
		Title:       "曲名",
		Artist:      "歌手",
		TrackNo:     "1",
	}
	// 专辑名与库里一致、专辑艺人变了：只该记 album_artist 一项。
	updates, cover, ovAlbum, ovArtist, fail := app.New().Tracks.AlbumMetaUpdates(track, app.AlbumTrackOverride{}, false,
		app.AlbumMetaEditRequest{AlbumName: "旧专辑", AlbumArtist: "新艺人"})
	if fail != nil {
		t.Fatalf("不该失败：%+v", fail)
	}
	if cover != nil || ovAlbum || ovArtist {
		t.Fatalf("没有 override 时不该有封面/覆盖标记：cover=%v ov=%v/%v", cover, ovAlbum, ovArtist)
	}
	if len(updates) != 1 || updates["album_artist"] != "新艺人" {
		t.Fatalf("只应记录专辑艺人一项，实际 %+v", updates)
	}
	if _, ok := updates["album"]; ok {
		t.Fatal("专辑名没变化时不该写入")
	}

	// 全部参数为空：一项都不该记。
	updates, _, _, _, _ = app.New().Tracks.AlbumMetaUpdates(track, app.AlbumTrackOverride{}, false, app.AlbumMetaEditRequest{})
	if len(updates) != 0 {
		t.Fatalf("空入参不该产生改动，实际 %+v", updates)
	}
}

func TestAlbumMetaUpdatesOverrideFields(t *testing.T) {
	track := model.Track{
		Album:       "旧专辑",
		AlbumArtist: "旧艺人",
		Title:       "旧曲名",
		Artist:      "旧歌手",
		TrackNo:     "1",
	}
	ov := app.AlbumTrackOverride{
		Title:       "新曲名",
		Artist:      "新歌手",
		Album:       "新专辑",
		AlbumArtist: "新专辑艺人",
		TrackNo:     "2",
		CoverData:   coverPNGDataURL(t),
	}
	updates, cover, ovAlbum, ovArtist, fail := app.New().Tracks.AlbumMetaUpdates(track, ov, true, app.AlbumMetaEditRequest{})
	if fail != nil {
		t.Fatalf("合法封面不该失败：%+v", fail)
	}
	want := map[string]string{
		"title":        "新曲名",
		"artist":       "新歌手",
		"album":        "新专辑",
		"album_artist": "新专辑艺人",
		"track":        "2",
	}
	for k, v := range want {
		if updates[k] != v {
			t.Fatalf("%s 应记为新值 %q，实际 %+v", k, v, updates)
		}
	}
	if !ovAlbum || !ovArtist {
		t.Fatalf("override 改了专辑名/专辑艺人要置位：%v/%v", ovAlbum, ovArtist)
	}
	if len(cover) == 0 {
		t.Fatal("合法的封面数据应解码成功")
	}

	// 覆盖值与库里相同：不算改动，也不能置位。
	updates, cover, ovAlbum, ovArtist, _ = app.New().Tracks.AlbumMetaUpdates(track, app.AlbumTrackOverride{Album: "旧专辑"}, true, app.AlbumMetaEditRequest{})
	if len(updates) != 0 || cover != nil || ovAlbum || ovArtist {
		t.Fatalf("同值 override 不该产生改动：%+v cover=%v ov=%v/%v", updates, cover, ovAlbum, ovArtist)
	}
}

func TestDecodeCoverRawRejectsBadInput(t *testing.T) {
	if b, fail := decodeCoverRaw("   "); b != nil || fail != nil {
		t.Fatalf("空串表示不改封面：b=%v fail=%+v", b, fail)
	}
	if _, fail := decodeCoverRaw("这不是 base64"); fail == nil || fail.code != "cover_invalid_base64" {
		t.Fatalf("非法 base64 应报 cover_invalid_base64，实际 %+v", fail)
	}
	// 空 base64（'' 的编码结果）仍是空串，按「不改封面」处理，不算错误。
	if b, fail := decodeCoverRaw(base64.StdEncoding.EncodeToString([]byte{})); b != nil || fail != nil {
		t.Fatalf("空 base64 应视为不改封面：b=%v fail=%+v", b, fail)
	}
	// data URL 但载荷为空：前缀被剥掉后 raw 变成空串，解出 0 字节。
	// 这是「提交了封面字段、但内容是空的」，必须报 cover_empty 而不是当作不改封面，
	// 否则前端会把一次错误提交当成功。
	for _, raw := range []string{"data:,", "data:;base64,"} {
		if _, fail := decodeCoverRaw(raw); fail == nil || fail.code != "cover_empty" {
			t.Fatalf("空载荷 data URL %q 应报 cover_empty，实际 %+v", raw, fail)
		}
	}
	// 超过 media.CoverEmbedMax 的封面必须拒收，避免把超大图写进标签。
	tooBig := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x00}, media.CoverEmbedMax+1))
	if _, fail := decodeCoverRaw(tooBig); fail == nil || fail.code != "cover_empty" {
		t.Fatalf("超过上限应报 cover_empty，实际 %+v", fail)
	}
	// 大小合法但不是图片：必须报「无法识别」，而不是当成封面写下去。
	junk := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("junk", 8)))
	if _, fail := decodeCoverRaw(junk); fail == nil || fail.code != "cover_unrecognized" {
		t.Fatalf("非图片数据应报 cover_unrecognized，实际 %+v", fail)
	}
}

func TestDecodeCoverRawAcceptsDataURLAndRawBase64(t *testing.T) {
	dataURL := coverPNGDataURL(t)
	b, fail := decodeCoverRaw(dataURL)
	if fail != nil || len(b) == 0 {
		t.Fatalf("data URL 封面应解码成功：b=%d fail=%+v", len(b), fail)
	}
	// 裸 base64（不带 data: 前缀）也必须认。
	raw := strings.TrimPrefix(dataURL, "data:image/png;base64,")
	b2, fail := decodeCoverRaw(raw)
	if fail != nil || len(b2) == 0 {
		t.Fatalf("裸 base64 封面应解码成功：b=%d fail=%+v", len(b2), fail)
	}
	if !bytes.Equal(b, b2) {
		t.Fatal("两种写法应得到同一张归一化封面")
	}
}

// 封面原始解码用例通过默认 app 服务走真实解码，再验证 HTTP 失败结构转换。
func decodeCoverRaw(raw string) ([]byte, *tagEditFail) {
	b, fail := app.New().Tracks.DecodeCoverRaw(raw)
	return b, toLocalTagFail(fail)
}
