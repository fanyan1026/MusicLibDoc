package fix

import (
	"errors"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/match"
)

func TestCheckReplaceLyricPick(t *testing.T) {
	cause := errors.New("HTTP 500")
	err := checkReplaceLyricPick(&match.PickResult{How: "direct_error", Err: cause}, 65)
	if err == nil || !strings.Contains(err.Error(), "可重试") || !errors.Is(err, cause) {
		t.Fatalf("平台直取失败必须保留可重试原因：%v", err)
	}
	if err := checkReplaceLyricPick(nil, 65); err == nil || !strings.Contains(err.Error(), "没找到匹配度") {
		t.Fatalf("nil 结果应提示没有匹配歌词：%v", err)
	}
	if err := checkReplaceLyricPick(&match.PickResult{Text: "  "}, 65); err == nil || !strings.Contains(err.Error(), "没找到匹配度") {
		t.Fatalf("空正文应提示没有匹配歌词：%v", err)
	}
	if err := checkReplaceLyricPick(&match.PickResult{Text: "[00:01.00]歌词"}, 65); err != nil {
		t.Fatalf("有效候选不应报错：%v", err)
	}
}
