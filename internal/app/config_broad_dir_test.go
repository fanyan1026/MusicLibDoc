package app

import (
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func TestBroadMusicDirWarningsForFnOSPoolRoots(t *testing.T) {
	body := map[string]any{"music_dirs": []interface{}{"/vol1", "/vol1/music", "/vol2/", "/music"}}
	warns := New().Config.BroadMusicDirWarnings(body)
	if len(warns) != 2 {
		t.Fatalf("应只对 /vol1、/vol2 两个池根告警，实际 %v", warns)
	}
	if !strings.Contains(warns[0], "/vol1") || !strings.Contains(warns[1], "/vol2") {
		t.Fatalf("告警应指出对应池根路径：%v", warns)
	}
	if got := New().Config.BroadMusicDirWarnings(map[string]any{"username": "alice"}); got != nil {
		t.Fatalf("未提交 music_dirs 时不应告警：%v", got)
	}
	allowed := New().Config.BroadMusicDirWarnings(map[string]any{"allowed_symlink_dirs": []interface{}{"/vol1", "/data/music"}})
	if len(allowed) != 1 || !strings.Contains(allowed[0], "软链白名单目录") || !strings.Contains(allowed[0], "/vol1") {
		t.Fatalf("软链白名单包含池根时应告警，实际 %v", allowed)
	}
}

func TestBroadPoolRootTargetResolvesSymlinkAlias(t *testing.T) {
	target, ok := broadPoolRootTarget("/music-alias", func(string) (string, error) {
		return "/vol1", nil
	})
	if !ok || target != "/vol1" {
		t.Fatalf("指向 /vol1 的软链别名应识别为池根，得到 target=%q ok=%v", target, ok)
	}
	if _, ok := broadPoolRootTarget("/vol2", func(string) (string, error) {
		return "/vol2", nil
	}); !ok {
		t.Fatal("字面 /vol2 应识别为池根")
	}
}

func TestNewBroadMusicDirWarningsSkipsExistingEntries(t *testing.T) {
	body := map[string]any{"music_dirs": []interface{}{"/vol1", "/vol2/"}}
	if got := newBroadMusicDirWarnings(body, nil); len(got) != 2 {
		t.Fatalf("首次保存应提示全部池根，实际 %v", got)
	}
	current := store.Obj{"music_dirs": []interface{}{"/vol1/"}}
	if got := newBroadMusicDirWarnings(body, current); len(got) != 1 || !strings.Contains(got[0], "/vol2/") {
		t.Fatalf("已存在的 /vol1 不应重复告警，只应提示新增 /vol2，实际 %v", got)
	}
}
