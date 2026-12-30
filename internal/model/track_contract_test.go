package model

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model/state"
)

func TestTrackCloneDeepCopiesMutableStateAndPreservesPresence(t *testing.T) {
	orig := Track{
		ID:      "t1",
		Year:    map[string]any{"raw": "2020"},
		Display: state.Display{ArtistFeat: []string{"A", "B"}},
		Extra:   map[string]any{"plugin": map[string]any{"k": "v"}},
		Scan: state.Scan{
			Issues: []Issue{{
				Code:  "tag_missing",
				Extra: map[string]any{"detail": map[string]any{"path": "/music/a.flac"}},
			}},
			FixedActions: []any{map[string]any{"action": "x"}},
		},
		Review: state.Review{
			Verify: &TrackVerify{Status: "ok", Extra: map[string]any{"nested": []any{"x"}}},
			Compare: &TrackCompare{
				Verdict: "same",
				Sig:     map[string]any{"mtime": float64(1)},
				Extra:   map[string]any{"note": map[string]any{"a": "b"}},
			},
		},
		LosslessState: state.LosslessState{Lossless: &TrackLossless{
			Level:   "hires",
			Reasons: []string{"ok"},
			Extra:   map[string]any{"raw": map[string]any{"x": 1}},
		}},
		ManualFlags: state.ManualFlags{ManualState: &Manual{
			Instrumental: true,
			Extra:        map[string]any{"legacy": map[string]any{"flags": []any{"a"}}},
		}},
	}
	orig.SetPresenceBits(0b10101)
	orig.SetAudioReadFailed(true)

	clone := orig.Clone()

	clone.Year.(map[string]any)["raw"] = "changed"
	clone.Extra["plugin"].(map[string]any)["k"] = "changed"
	clone.Issues[0].Extra["detail"].(map[string]any)["path"] = "/changed"
	clone.ArtistFeat[0] = "changed"
	clone.FixedActions[0].(map[string]any)["action"] = "changed"
	clone.Verify.Extra["nested"].([]any)[0] = "changed"
	clone.Compare.Sig.(map[string]any)["mtime"] = float64(2)
	clone.Compare.Extra["note"].(map[string]any)["a"] = "changed"
	clone.Lossless.Reasons[0] = "changed"
	clone.Lossless.Extra["raw"].(map[string]any)["x"] = 2
	clone.ManualState.Extra["legacy"].(map[string]any)["flags"].([]any)[0] = "changed"

	if got := orig.Year.(map[string]any)["raw"]; got != "2020" {
		t.Fatalf("Year 被深拷贝污染：%v", got)
	}
	if got := orig.Extra["plugin"].(map[string]any)["k"]; got != "v" {
		t.Fatalf("Extra 被深拷贝污染：%v", got)
	}
	if got := orig.Issues[0].Extra["detail"].(map[string]any)["path"]; got != "/music/a.flac" {
		t.Fatalf("Issues 被深拷贝污染：%v", got)
	}
	if orig.ArtistFeat[0] != "A" {
		t.Fatalf("ArtistFeat 被深拷贝污染：%v", orig.ArtistFeat)
	}
	if orig.FixedActions[0].(map[string]any)["action"] != "x" {
		t.Fatalf("FixedActions 被深拷贝污染：%v", orig.FixedActions)
	}
	if orig.Verify.Extra["nested"].([]any)[0] != "x" {
		t.Fatalf("Verify 被深拷贝污染：%v", orig.Verify.Extra)
	}
	if orig.Compare.Sig.(map[string]any)["mtime"] != float64(1) {
		t.Fatalf("Compare.Sig 被深拷贝污染：%v", orig.Compare.Sig)
	}
	if orig.Compare.Extra["note"].(map[string]any)["a"] != "b" {
		t.Fatalf("Compare.Extra 被深拷贝污染：%v", orig.Compare.Extra)
	}
	if orig.Lossless.Reasons[0] != "ok" {
		t.Fatalf("Lossless.Reasons 被深拷贝污染：%v", orig.Lossless.Reasons)
	}
	if orig.Lossless.Extra["raw"].(map[string]any)["x"] != 1 {
		t.Fatalf("Lossless.Extra 被深拷贝污染：%v", orig.Lossless.Extra)
	}
	if orig.ManualState.Extra["legacy"].(map[string]any)["flags"].([]any)[0] != "a" {
		t.Fatalf("ManualState 被深拷贝污染：%v", orig.ManualState.Extra)
	}
	if clone.PresenceBits() != orig.PresenceBits() || clone.PresenceBits() != 0b10101 {
		t.Fatalf("Clone 应原样保留 presence bits：%x", clone.PresenceBits())
	}
	if !clone.HasAudioReadFailed() || !orig.HasAudioReadFailed() {
		t.Fatalf("Clone 应保留瞬时音频读取失败标记")
	}
}

func TestLibraryTrackKeysAndTrackListAreOrdered(t *testing.T) {
	var nilLib *Library
	if got := nilLib.TrackKeys(); got != nil {
		t.Fatalf("nil Library.TrackKeys 应为 nil：%v", got)
	}
	if got := nilLib.TrackList(); got != nil {
		t.Fatalf("nil Library.TrackList 应为 nil：%v", got)
	}

	lib := &Library{Tracks: map[string]Track{
		"b": {ID: "b", Name: "B"},
		"a": {ID: "a", Name: "A"},
		"c": {ID: "c", Name: "C"},
	}}
	keys := lib.TrackKeys()
	if len(keys) != 3 || keys[0] != "a" || keys[1] != "b" || keys[2] != "c" {
		t.Fatalf("TrackKeys 应按字典序：%v", keys)
	}
	list := lib.TrackList()
	if len(list) != 3 || list[0].ID != "a" || list[1].ID != "b" || list[2].ID != "c" {
		t.Fatalf("TrackList 应按 ID 排序：%+v", list)
	}

	clone := lib.Clone()
	tr := clone.Tracks["a"]
	tr.Extra = map[string]any{"mutated": true}
	clone.Tracks["a"] = tr
	if lib.Tracks["a"].Extra != nil {
		t.Fatalf("Library.Clone 曲目容器应深拷贝：%v", lib.Tracks["a"].Extra)
	}
}

func TestTrackManualReadWriteUsesDetachedCopy(t *testing.T) {
	track := Track{ID: "t1"}
	if got := track.LoadManual(); got != nil {
		t.Fatalf("未写入人工标记时 LoadManual 应为 nil：%+v", got)
	}

	m := &Manual{Instrumental: true, Extra: map[string]any{"plugin": map[string]any{"k": "v"}}}
	track.WriteManual(m)
	if track.ManualState == nil || !track.Manual {
		t.Fatalf("WriteManual 应写入标记并维护 Boolean 位：%+v %v", track.ManualState, track.Manual)
	}
	m.Extra["plugin"].(map[string]any)["k"] = "changed"
	m.Instrumental = false
	if !track.ManualState.Instrumental || track.ManualState.Extra["plugin"].(map[string]any)["k"] != "v" {
		t.Fatalf("WriteManual 应保存副本，不能与入参共享容器：%+v", track.ManualState)
	}

	loaded := track.LoadManual()
	loaded.Extra["plugin"].(map[string]any)["k"] = "changed-again"
	if track.ManualState.Extra["plugin"].(map[string]any)["k"] != "v" {
		t.Fatalf("LoadManual 应返回副本，不能污染曲目：%+v", track.ManualState)
	}

	track.WriteManual(nil)
	if track.ManualState != nil || track.Manual {
		t.Fatalf("WriteManual(nil) 应清空人工标记：%+v %v", track.ManualState, track.Manual)
	}
	var nilTrack *Track
	nilTrack.WriteManual(m)
}
