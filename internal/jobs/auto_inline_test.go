package jobs_test

import (
	"encoding/json"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
)

// 有内嵌歌词但没有同名 .lrc 的曲目必须被判为需要处理，否则自动刮削会
// 因 status=ok 跳过它，导致用户的专辑入库后既不下歌词也不发通知。
func TestAutoNeedsActionInlineOnly(t *testing.T) {
	cases := []struct {
		name string
		t    map[string]any
		want bool
	}{
		{
			name: "内嵌歌词但无 lrc：需要处理（联网下载补 .lrc）",
			t:    map[string]any{"lrc_path": "", "inline_key": "LYRICS", "status": "ok"},
			want: true,
		},
		{
			name: "既无 lrc 也无内嵌：需要处理",
			t:    map[string]any{"lrc_path": "", "inline_key": "", "status": "ok"},
			want: true,
		},
		{
			name: "有 lrc 且状态 ok：不需处理",
			t:    map[string]any{"lrc_path": "/m/a.lrc", "inline_key": "", "status": "ok"},
			want: false,
		},
		{
			name: "纯音乐跳过",
			t:    map[string]any{"lrc_path": "", "inline_key": "", "status": "ok", "instrumental": true},
			want: false,
		},
		{
			name: "有内嵌也有 lrc 但状态 bad：需要处理",
			t:    map[string]any{"lrc_path": "/m/a.lrc", "inline_key": "LYRICS", "status": "bad"},
			want: true,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := jobs.AutoNeedsAction(codec.TrackFromObj(c.t)); got != c.want {
				t.Fatalf("jobs.AutoNeedsAction()=%v, want %v", got, c.want)
			}
		})
	}
}

// 自动刮削状态快照的 JSON 字段与旧 map 协议一致；空 parts 省略字段。
func TestAutoScrapeSnapshotJSONContract(t *testing.T) {
	snap := jobs.AutoScrapeSnapshot{
		Enabled: true, MaxBatch: 200, LastRun: 123, LastStatus: "ok",
		LastSummary: "完成", Busy: false, LastSummaryParts: []interface{}{"a"},
	}
	raw, err := json.Marshal(snap)
	if err != nil || string(raw) != `{"enabled":true,"max_batch":200,"last_run":123,"last_status":"ok","last_summary":"完成","busy":false,"last_summary_parts":["a"]}` {
		t.Fatalf("状态快照 JSON 不符：%s %v", raw, err)
	}
	raw, err = json.Marshal(jobs.AutoScrapeSnapshot{})
	if err != nil || string(raw) != `{"enabled":false,"max_batch":0,"last_run":0,"last_status":"","last_summary":"","busy":false}` {
		t.Fatalf("空状态快照应省略 parts：%s %v", raw, err)
	}
}
