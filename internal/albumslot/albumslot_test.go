package albumslot

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

func TestTrackSlotMapKeepsDuplicateAndEmptyIDs(t *testing.T) {
	meta := model.Album{Extra: map[string]any{"songs": []string{"晴天", "夜曲"}}}
	tracks := []model.Track{
		{ID: "dup", Path: "/m/1.flac", Title: "晴天", TrackNo: "1"},
		{ID: "dup", Path: "/m/2.flac", Title: "夜曲", TrackNo: "2"},
	}
	out, kind := TrackSlotMap(tracks, meta)
	if kind != "strong" || len(out) != 2 {
		t.Fatalf("重复 ID 仍应对齐为 strong/2，实际 kind=%q len=%d out=%v", kind, len(out), out)
	}
	if got := out["dup"]; got.No != 1 || got.How != "strong" {
		t.Fatalf("首首曲目应保留 ID 键：%v", got)
	}
	if got := out["/m/2.flac"]; got.No != 2 || got.How != "strong" {
		t.Fatalf("重复 ID 应回退 Path 键：%v", out)
	}

	emptyTracks := []model.Track{
		{Path: "/m/a.flac", Title: "晴天", TrackNo: "1"},
		{Path: "/m/b.flac", Title: "夜曲", TrackNo: "2"},
	}
	out, kind = TrackSlotMap(emptyTracks, meta)
	if kind != "strong" || len(out) != 2 {
		t.Fatalf("空 ID 仍应对齐为 strong/2，实际 kind=%q len=%d out=%v", kind, len(out), out)
	}
	if got := out["/m/a.flac"]; got.No != 1 {
		t.Fatalf("空 ID 应按 Path 回退：%v", out)
	}
}

func TestTrackSlotMapNoMatchUsesNoneKind(t *testing.T) {
	meta := model.Album{Extra: map[string]any{"songs": []string{"另一首歌"}}}
	tracks := []model.Track{{ID: "t1", Path: "/m/1.flac", Title: "完全无关", TrackNo: "1"}}
	out, kind := TrackSlotMap(tracks, meta)
	if kind != "none" {
		t.Fatalf("有平台曲目表但一首没对上时 kind 应为 none，实际 %q", kind)
	}
	if len(out) != 0 {
		t.Fatalf("没有对齐时不应产生槽位：%v", out)
	}
}

func TestSimilarTitleAndBracketHead(t *testing.T) {
	if !similarTitle("Shape of You", "Shape of You (Live)") {
		t.Fatal("同一首歌的 Live 版本应判为相似")
	}
	if similarTitle("晴天", "夜曲") {
		t.Fatal("不同歌曲不应判为相似")
	}
	if got := splitBracketHead("Song (Live) "); got != "Song " {
		t.Fatalf("splitBracketHead=%q", got)
	}
	if got := splitBracketHead("无括注"); got != "无括注" {
		t.Fatalf("无括注应原样返回，实际 %q", got)
	}
}
