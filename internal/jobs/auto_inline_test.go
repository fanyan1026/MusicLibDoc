package jobs_test

import (
	"github.com/fanyan1026/MusicLibDoc/internal/core"

	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
)

// 有内嵌歌词但没有同名 .lrc 的曲目必须被判为需要处理，否则自动刮削会
// 因 status=ok 跳过它，导致用户的专辑入库后既不下歌词也不发通知。
func TestAutoNeedsActionInlineOnly(t *testing.T) {
	cases := []struct {
		name string
		t    core.Obj
		want bool
	}{
		{
			name: "内嵌歌词但无 lrc：需要处理（联网下载补 .lrc）",
			t:    core.Obj{"lrc_path": "", "inline_key": "LYRICS", "status": "ok"},
			want: true,
		},
		{
			name: "既无 lrc 也无内嵌：需要处理",
			t:    core.Obj{"lrc_path": "", "inline_key": "", "status": "ok"},
			want: true,
		},
		{
			name: "有 lrc 且状态 ok：不需处理",
			t:    core.Obj{"lrc_path": "/m/a.lrc", "inline_key": "", "status": "ok"},
			want: false,
		},
		{
			name: "纯音乐跳过",
			t:    core.Obj{"lrc_path": "", "inline_key": "", "status": "ok", "instrumental": true},
			want: false,
		},
		{
			name: "有内嵌也有 lrc 但状态 bad：需要处理",
			t:    core.Obj{"lrc_path": "/m/a.lrc", "inline_key": "LYRICS", "status": "bad"},
			want: true,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := jobs.AutoNeedsAction(c.t); got != c.want {
				t.Fatalf("jobs.AutoNeedsAction()=%v, want %v", got, c.want)
			}
		})
	}
}
