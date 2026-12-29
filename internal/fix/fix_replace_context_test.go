package fix_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/fix"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// 重下歌词任务必须把任务上下文传进平台检索：任务取消后不能继续等平台请求超时。
func TestReplaceLyricBoundsSearchByContext(t *testing.T) {
	initFixTagsTestDB(t)
	cfg := store.LoadConfig()
	cfg["providers"] = map[string]interface{}{
		"netease": true, "qq": false, "kugou": false, "kuwo": false, "lrclib": false,
	}
	if err := store.SaveConfig(cfg); err != nil {
		t.Fatalf("保存平台开关失败：%v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	track := model.Track{ID: "replace-ctx", Name: "song.flac", Path: "/music/song.flac", Title: "测试歌", Artist: "测试歌手"}
	done := make(chan error, 1)
	start := time.Now()
	go func() {
		_, err := fix.RunActionWithOptions(ctx, &track, "replace_lyric", model.Issue{}, true, core.LyricWriteOptions{})
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("已取消的任务不应重下歌词成功")
		}
		if !strings.Contains(err.Error(), "平台没找到") {
			t.Fatalf("取消后应快速结束检索，实际错误：%v", err)
		}
		if time.Since(start) > 2*time.Second {
			t.Fatalf("已取消的任务仍等待平台检索 %v", time.Since(start))
		}
	case <-time.After(2 * time.Second):
		t.Fatal("已取消的任务仍阻塞在平台歌词检索")
	}
}
