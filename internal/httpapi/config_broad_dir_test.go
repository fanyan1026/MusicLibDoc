package httpapi

import (
	"strings"
	"testing"
)

func TestBroadMusicDirWarningsForFnOSPoolRoots(t *testing.T) {
	body := RequestBody{"music_dirs": []interface{}{"/vol1", "/vol1/music", "/vol2/", "/music"}}
	warns := broadMusicDirWarnings(body)
	if len(warns) != 2 {
		t.Fatalf("应只对 /vol1、/vol2 两个池根告警，实际 %v", warns)
	}
	if !strings.Contains(warns[0], "/vol1") || !strings.Contains(warns[1], "/vol2") {
		t.Fatalf("告警应指出对应池根路径：%v", warns)
	}
	if got := broadMusicDirWarnings(RequestBody{"username": "alice"}); got != nil {
		t.Fatalf("未提交 music_dirs 时不应告警：%v", got)
	}
}
