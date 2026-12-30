package scan

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
)

func TestScanResultTypedTracksView(t *testing.T) {
	res := ScanResult{Tracks: codec.TracksFromObj([]map[string]any{
		{"id": "t1", "title": "晴天", "status": "ok", "custom": "keep"},
		{"id": "t2", "title": "七里香", "status": "warn"},
	})}
	typed := res.TypedTracks()
	if len(typed) != 2 || typed[0].ID != "t1" || typed[0].Title != "晴天" {
		t.Fatalf("TypedTracks=%#v", typed)
	}
	back := codec.Obj(typed[0])
	if core.Str(back["custom"]) != "keep" || core.Str(back["status"]) != "ok" {
		t.Fatalf("TypedTracks 转回丢字段：%v", back)
	}
	if empty := (ScanResult{}).TypedTracks(); len(empty) != 0 {
		t.Fatalf("空结果应返回空切片：%#v", empty)
	}
}
