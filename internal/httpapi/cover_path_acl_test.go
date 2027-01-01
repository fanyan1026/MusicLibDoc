package httpapi

// 封面下发的路径收口。
//
// ACL 校验的是「音频路径 / 专辑目录」，而真正下发的可能是库里的
// cover_embedded_path。历史数据或手改把这条路径指到库外时，只凭目录 ACL
// 放行等于把任意文件当图片发出去；这里锁住「库外封面必须 404」。

import (
	"encoding/base64"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/media"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// 1x1 透明 PNG
const tinyPNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="

func writePNG(t *testing.T, path string) {
	t.Helper()
	data, err := base64.StdEncoding.DecodeString(tinyPNG)
	if err != nil {
		t.Fatalf("decode png: %v", err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("write png: %v", err)
	}
}

// coverFixture 造一首真实落库的曲目：音频在配置的音乐目录里（ACL 会放行），
// 封面路径由调用方决定，用来区分「目录内合法」与「库外越权」。
func coverFixture(t *testing.T, coverInAlbumDir bool) (trackID string) {
	t.Helper()
	httpapiEnv(t)
	dir := t.TempDir()
	cfg := store.LoadConfig()
	cfg["music_dirs"] = []interface{}{dir}
	if err := store.SaveConfig(cfg); err != nil {
		t.Fatalf("保存配置失败：%v", err)
	}
	waitDirCheckIdle(t)
	audio := filepath.Join(dir, "a.mp3")
	if err := os.WriteFile(audio, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	coverDir := dir
	if !coverInAlbumDir {
		coverDir = t.TempDir()
	}
	cover := filepath.Join(coverDir, "cover.png")
	writePNG(t, cover)
	id := "t1"
	rec := map[string]any{"id": id, "name": "歌", "path": audio, "album_id": "al1",
		"album_dir": dir, "cover_embedded_path": cover}
	if err := saveHTTPTestTracks([]map[string]any{rec}, nil); err != nil {
		t.Fatalf("造曲库失败：%v", err)
	}
	if httpTestTrackObj(id) == nil {
		t.Fatal("曲目没落库")
	}
	return id
}

func TestTrackCoverRejectsPathOutsideLibrary(t *testing.T) {
	id := coverFixture(t, false)
	rec := serveAdmin(t, http.MethodGet, "/api/track/cover?track_id="+id, "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("库外封面路径应 404，实际 %d（%d 字节）", rec.Code, rec.Body.Len())
	}
}

func TestTrackCoverServesPathInsideAlbumDir(t *testing.T) {
	id := coverFixture(t, true)
	rec := serveAdmin(t, http.MethodGet, "/api/track/cover?track_id="+id, "")
	if rec.Code != http.StatusOK || rec.Body.Len() == 0 {
		t.Fatalf("专辑目录内的封面应正常下发，实际 %d（%d 字节）", rec.Code, rec.Body.Len())
	}
}

// 空 trackPath 不能绕过 ACL：即使 cover_hash 缓存文件存在也不应下发。
func TestTrackCoverRejectsEmptyTrackPathWithCoverHash(t *testing.T) {
	httpapiEnv(t)
	hash := strings.Repeat("a", 64)
	orig := media.CoverStorePath(hash)
	if err := os.MkdirAll(filepath.Dir(orig), 0o750); err != nil {
		t.Fatal(err)
	}
	writePNG(t, orig)
	id := "empty-path"
	rec := map[string]any{"id": id, "name": "歌", "path": "", "album_id": "al-empty",
		"album_dir": "", "cover_hash": hash}
	if err := saveHTTPTestTracks([]map[string]any{rec}, nil); err != nil {
		t.Fatalf("造曲库失败：%v", err)
	}
	resp := serveAdmin(t, http.MethodGet, "/api/track/cover?track_id="+id, "")
	if resp.Code == http.StatusOK {
		t.Fatalf("空路径曲目不应凭 cover_hash 下发封面，实际 %d", resp.Code)
	}
}
