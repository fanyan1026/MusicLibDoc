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

func TestMetaSongMetaKeepsSlotAlignment(t *testing.T) {
	meta := model.Album{Extra: map[string]any{
		"songs": []string{"一", "二", "三", "四"},
		"songs_meta": []interface{}{
			map[string]any{"id": "s1", "duration": 100},
			nil,
			map[string]any{"id": "s3", "duration": 300},
			"bad",
		},
	}}
	smeta := metaSongMeta(meta)
	if len(smeta) != 4 || smeta[0].ID != "s1" || smeta[1].ID != "" || smeta[2].ID != "s3" || smeta[3].ID != "" {
		t.Fatalf("缺项应保留零值占位: %+v", smeta)
	}
	tracks := []model.Track{
		{ID: "t1", Title: "一", TrackNo: "1"},
		{ID: "t2", Title: "二", TrackNo: "2"},
		{ID: "t3", Title: "三", TrackNo: "3"},
		{ID: "t4", Title: "四", TrackNo: "4"},
	}
	out, kind := TrackSlotMap(tracks, meta)
	if kind != "strong" {
		t.Fatalf("应完整对齐，实际 %q", kind)
	}
	if out["t2"].SongID != "" || out["t4"].SongID != "" {
		t.Fatalf("缺失槽位不应借用后一首的 SongID: %+v", out)
	}
	if out["t3"].SongID != "s3" || out["t3"].No != 3 {
		t.Fatalf("后续槽位不能左移: %+v", out["t3"])
	}
}

func TestOrderTracksByNumberUsesDiscAndDuplicateTitles(t *testing.T) {
	seq := orderTracksByNumber([]model.Track{
		{ID: "d2b1", Title: "B", Disc: "2", TrackNo: "1"},
		{ID: "d2b2", Title: "B", Disc: "2", TrackNo: "2"},
		{ID: "d1a", Title: "A", Disc: "1", TrackNo: "1"},
		{ID: "d1b", Title: "B", Disc: "1", TrackNo: "2"},
	})
	want := []string{"d1a", "d1b", "d2b1", "d2b2"}
	for i, w := range want {
		if seq[i].ID != w {
			t.Fatalf("双碟排序第 %d 位应为 %s，实际 %v", i, w, seq)
		}
	}

	meta := model.Album{Extra: map[string]any{"songs": []string{"A", "B", "B", "B"}}}
	tracks := []model.Track{
		{ID: "d1a", Title: "A", Disc: "1", TrackNo: "1"},
		{ID: "d1b", Title: "B", Disc: "1", TrackNo: "2"},
		{ID: "d2b1", Title: "B", Disc: "2", TrackNo: "1"},
		{ID: "d2b2", Title: "B", Disc: "2", TrackNo: "2"},
	}
	out, _ := TrackSlotMap(tracks, meta)
	if got := out["d1b"].No; got != 2 {
		t.Fatalf("disc1 的 B 应落在 slot2，实际 slot%d（%+v）", got, out)
	}
}
