package httpapi

// ServeAudio 是「点播放」的唯一出口，此前 0% 覆盖。它同时负责：Range 断点续播、
// 404/403 的错误码区分、以及各种需要转码的格式兜底。写错一处用户看到的就是
// 「加载失败」或进度条 0/0，而日志里什么都没有。

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

func writeFakeWav(t *testing.T) (string, []byte) {
	t.Helper()
	dir := t.TempDir()
	p := filepath.Join(dir, "song.wav")
	body := make([]byte, 256)
	copy(body[0:4], "RIFF")
	copy(body[8:12], "WAVE")
	if err := os.WriteFile(p, body, 0o644); err != nil {
		t.Fatal(err)
	}
	return p, body
}

func TestServeAudioFullAndRange(t *testing.T) {
	p, body := writeFakeWav(t)

	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/api/audio?id=x", nil)
	ServeAudio(w, r, core.Obj{}, p)
	res := w.Result()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("完整请求应 200，实际 %d", res.StatusCode)
	}
	if ct := res.Header.Get("Content-Type"); ct != "audio/wav" {
		t.Fatalf("wav 的 Content-Type 应为 audio/wav，实际 %q", ct)
	}
	if res.Header.Get("Accept-Ranges") != "bytes" {
		t.Fatal("必须声明 Accept-Ranges: bytes，否则播放器不能拖进度")
	}
	if res.ContentLength != int64(len(body)) {
		t.Fatalf("Content-Length 应为 %d，实际 %d", len(body), res.ContentLength)
	}

	// Range：断点续播 / 拖动进度条依赖 206
	w2 := httptest.NewRecorder()
	r2 := httptest.NewRequest(http.MethodGet, "/api/audio?id=x", nil)
	r2.Header.Set("Range", "bytes=0-9")
	ServeAudio(w2, r2, core.Obj{}, p)
	res2 := w2.Result()
	if res2.StatusCode != http.StatusPartialContent {
		t.Fatalf("Range 请求应 206，实际 %d", res2.StatusCode)
	}
	if cr := res2.Header.Get("Content-Range"); cr != "bytes 0-9/256" {
		t.Fatalf("Content-Range 异常：%q", cr)
	}
	if n := len(w2.Body.Bytes()); n != 10 {
		t.Fatalf("只应返回 10 字节，实际 %d", n)
	}

	// 越界 Range 应 416，而不是把整个文件再发一遍
	w3 := httptest.NewRecorder()
	r3 := httptest.NewRequest(http.MethodGet, "/api/audio?id=x", nil)
	r3.Header.Set("Range", "bytes=9999-")
	ServeAudio(w3, r3, core.Obj{}, p)
	if w3.Result().StatusCode != http.StatusRequestedRangeNotSatisfiable {
		t.Fatalf("越界 Range 应 416，实际 %d", w3.Result().StatusCode)
	}
}

func TestServeAudioMissingAndDirectory(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "nope.mp3")
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/api/audio?id=x", nil)
	ServeAudio(w, r, core.Obj{}, missing)
	res := w.Result()
	if res.StatusCode != http.StatusNotFound {
		t.Fatalf("文件不存在应 404，实际 %d", res.StatusCode)
	}
	if !strings.Contains(w.Body.String(), "audio_not_found") {
		t.Fatalf("应返回 audio_not_found 错误码，实际 %s", w.Body.String())
	}
	if res.Header.Get("Content-Length") != "" {
		t.Fatal("打不开文件时不能声称有 Content-Length（播放器会以为文件损坏）")
	}

	// 目录：Stat 成功但是目录 → 404 而不是把目录当文件 ServeContent
	w2 := httptest.NewRecorder()
	r2 := httptest.NewRequest(http.MethodGet, "/api/audio?id=x", nil)
	ServeAudio(w2, r2, core.Obj{}, dir)
	if w2.Result().StatusCode != http.StatusNotFound {
		t.Fatalf("目录应 404，实际 %d", w2.Result().StatusCode)
	}
}
