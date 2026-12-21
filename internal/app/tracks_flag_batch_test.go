package app

// 批量「取消标记」的闭环：预检只预览、真跑必须真落盘。
// 这里覆盖过一个真实的静默 no-op——批量 clear 曾把 SetFlag 的 dryRun 写死成 true，
// 撤销全落在被丢弃的副本上，接口返回成功但曲库里三种人工标记一个都没掉。

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/fix"
	"github.com/fanyan1026/MusicLibDoc/internal/library"
)

func TestFlagTracksClearReallyClears(t *testing.T) {
	dir := t.TempDir()
	audio := filepath.Join(dir, "a.mp3")
	lrc := filepath.Join(dir, "a.lrc")
	if err := os.WriteFile(audio, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(lrc, []byte("[00:01.00]一句\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	useTempConfig(t, core.Obj{"music_dirs": []interface{}{dir}})

	rec := core.Obj{
		"id": "t-clear", "name": "歌", "path": audio, "lrc_path": lrc,
		"manual": core.Obj{"perfect": true, "instrumental": true, "notbilingual": true},
	}
	if err := library.Tracks.SaveBatch([]core.Obj{rec}, nil); err != nil {
		t.Fatalf("造曲库失败：%v", err)
	}
	s := New()

	// 一、预检：不动磁盘，回显记录与单曲预检一致（保持原样）。
	if _, err := s.FlagTracks([]string{"t-clear"}, "clear", true, true); err != nil {
		t.Fatalf("预检报错：%v", err)
	}
	if manual := fix.ManualOf(library.Tracks.Get("t-clear")); manual["perfect"] != true {
		t.Fatalf("预检不该动磁盘：%v", manual)
	}

	// 二、真跑：三种人工标记必须真的从落盘记录里消失。
	if _, err := s.FlagTracks([]string{"t-clear"}, "clear", true, false); err != nil {
		t.Fatalf("批量取消标记报错：%v", err)
	}
	manual := fix.ManualOf(library.Tracks.Get("t-clear"))
	for _, k := range []string{"instrumental", "perfect", "notbilingual"} {
		if manual[k] == true {
			t.Fatalf("批量取消标记没落盘，%s 仍是 true：%v", k, manual)
		}
	}
}
