package trackissue

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

func TestSetListAndDrop(t *testing.T) {
	var rec model.Track
	Set(&rec, nil)
	if got := List(rec); len(got) != 0 {
		t.Fatalf("空问题列表应返回空切片，实际 %d 条", len(got))
	}
	if Label("lyric_missing") != "缺歌词" || Label("unknown_code") != "" {
		t.Fatalf("问题标签映射不符合预期")
	}
	Set(&rec, []model.Issue{
		{Code: "lyric_missing", Extra: map[string]any{"extra": map[string]any{"k": "v"}}},
		{Code: "tag_mismatch"},
	})
	if len(List(rec)) != 2 {
		t.Fatalf("应保留 2 条问题")
	}
	if got := Extra(List(rec)[0]); got["k"] != "v" {
		t.Fatalf("extra 载荷读取错误: %#v", got)
	}
	Drop(&rec, "lyric_missing")
	if got := List(rec); len(got) != 1 || got[0].Code != "tag_mismatch" {
		t.Fatalf("Drop 后应只剩 tag_mismatch: %#v", got)
	}
}
