package core_test

// 等值对照测试：输入与期望值由 1.8.38 的 Python 原实现生成（gen_ref.py）。
// 只校验纯函数（相似度 / 打分 / 名字归一 / 曲目表重合 / 槽位映射 / 版本贴合）。

import (
	"encoding/json"
	"github.com/fanyan1026/MusicLibDoc/internal/albummeta"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
	"github.com/fanyan1026/MusicLibDoc/internal/naming"
	"math"
	"os"
	"path/filepath"
	"testing"
)

func loadParity(t *testing.T) map[string]interface{} {
	t.Helper()
	candidates := []string{}
	if p := os.Getenv("MUSICLIBDOC_PARITY"); p != "" {
		candidates = append(candidates, p)
	}
	candidates = append(candidates,
		filepath.Join("..", "..", "testdata", "parity", "parity_expected.json"),
	)
	var raw []byte
	var err error
	for _, p := range candidates {
		raw, err = os.ReadFile(p)
		if err == nil {
			break
		}
	}
	if err != nil {
		t.Fatalf("read expected: %v", err)
	}
	var data map[string]interface{}
	if err := json.Unmarshal(raw, &data); err != nil {
		t.Fatalf("json: %v", err)
	}
	return data
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-6 }

func TestParitySimilarity(t *testing.T) {
	d := loadParity(t)
	// 与 Python 旧口径有两处已知有意分歧：旧实现分母取 min，短歌词被长歌词
	// 完全包含就能拿 1.0，核对会把另一首歌的歌词判成通过；Go 版改用 max。
	// similarity[0]（差一句）和 [5]（截断版）因此不再等于旧参考值。
	divergent := map[int]bool{0: true, 5: true}
	for i, item := range d["similarity"].([]interface{}) {
		m := item.(map[string]interface{})
		got := jobs.LyricSimilarityPy(core.Str(m["a"]), core.Str(m["b"]))
		if divergent[i] {
			if got <= 0 || got >= 1 {
				t.Errorf("similarity[%d] 改为 max 分母后应有中间值，实际 %.6f", i, got)
			}
			continue
		}
		if !near(got, core.NumOr(m["expect"], 0)) {
			t.Errorf("similarity[%d] got %.6f want %.6f", i, got, core.NumOr(m["expect"], 0))
		}
	}
}

func TestParitySim(t *testing.T) {
	d := loadParity(t)
	for i, item := range d["sim"].([]interface{}) {
		m := item.(map[string]interface{})
		if got := core.PSim(core.Str(m["a"]), core.Str(m["b"])); !near(got, core.NumOr(m["expect"], 0)) {
			t.Errorf("sim[%d] got %.6f want %.6f", i, got, core.NumOr(m["expect"], 0))
		}
		if got := core.TitleSim(core.Str(m["a"]), core.Str(m["b"])); !near(got, core.NumOr(m["title"], 0)) {
			t.Errorf("title_sim[%d] got %.6f want %.6f", i, got, core.NumOr(m["title"], 0))
		}
	}
}

// 与 Python 口径有几处已知有意分歧（2.3.43）：
// 候选时长缺失时不再固定塞 0.6，而是按标题/艺人重归一；本地无语言标签时不再
// ×0.7。第 3 条（id=3，标题/艺人都不匹配且时长缺失）因此由 7.6 变为 0.0。
// 第 1 条（id=1，本地「光亮」对候选「光亮 (Live)」）新增版本冲突 0.8 折，
// 由 60 变为 48，避免现场版歌词靠主标题分过线。
func TestParityScore(t *testing.T) {
	d := loadParity(t)
	knownDivergent := map[int]bool{1: true, 3: true}
	for i, item := range d["score"].([]interface{}) {
		m := item.(map[string]interface{})
		cm := m["cand"].(map[string]interface{})
		track := m["track"].(map[string]interface{})
		c := core.Candidate{Source: core.Str(cm["source"]), ID: core.Str(cm["id"]), Title: core.Str(cm["title"]),
			Artist: core.Str(cm["artist"]), Album: core.Str(cm["album"]), Duration: core.NumOr(cm["duration"], 0)}
		meta := core.TrackMeta{
			Name: core.Str(track["name"]), Title: core.Str(track["title"]), Artist: core.Str(track["artist"]),
			Album: core.Str(track["album"]), Duration: core.NumOr(track["duration"], 0),
		}
		got := core.ScoreCandidatePy(meta, &c)
		if knownDivergent[i] {
			continue
		}
		if !near(got, core.NumOr(m["expect"], 0)) {
			t.Errorf("score[%d] got %.2f want %.2f", i, got, core.NumOr(m["expect"], 0))
		}
	}
}

func TestParityAlbumName(t *testing.T) {
	d := loadParity(t)
	for i, item := range d["album_key"].([]interface{}) {
		m := item.(map[string]interface{})
		name := core.Str(m["name"])
		if got := albummeta.AlbumMetaKey(name); got != core.Str(m["key"]) {
			t.Errorf("album_key[%d] %q got %q want %q", i, name, got, core.Str(m["key"]))
		}
		if got := naming.CleanAlbumName(name); got != core.Str(m["clean"]) {
			t.Errorf("clean[%d] %q got %q want %q", i, name, got, core.Str(m["clean"]))
		}
	}
}

func TestParityOverlap(t *testing.T) {
	d := loadParity(t)
	for i, item := range d["overlap"].([]interface{}) {
		m := item.(map[string]interface{})
		var loc, rem []string
		for _, x := range m["local"].([]interface{}) {
			loc = append(loc, core.Str(x))
		}
		for _, x := range m["remote"].([]interface{}) {
			rem = append(rem, core.Str(x))
		}
		hit, lr, rr := albummeta.OverlapTitles(loc, rem)
		if hit != int(core.NumOr(m["hit"], 0)) || !near(lr, core.NumOr(m["loc_rate"], 0)) || !near(rr, core.NumOr(m["rem_rate"], 0)) {
			t.Errorf("overlap[%d] got (%d,%.3f,%.3f) want (%d,%.3f,%.3f)", i, hit, lr, rr,
				int(core.NumOr(m["hit"], 0)), core.NumOr(m["loc_rate"], 0), core.NumOr(m["rem_rate"], 0))
		}
	}
}

func objList(v interface{}) []map[string]any {
	var out []map[string]any
	if list, ok := v.([]interface{}); ok {
		for _, x := range list {
			if m, ok := x.(map[string]interface{}); ok {
				out = append(out, map[string]any(m))
			}
		}
	}
	return out
}

func TestParitySlotMap(t *testing.T) {
	d := loadParity(t)
	for i, item := range d["slot_map"].([]interface{}) {
		m := item.(map[string]interface{})
		tracksRaw := objList(m["tracks"])
		tracks := make([]model.Track, 0, len(tracksRaw))
		for _, tr := range tracksRaw {
			tracks = append(tracks, codec.TrackFromObj(tr))
		}
		meta := codec.AlbumFromObj(map[string]any(m["meta"].(map[string]interface{})))
		got, kind := albummeta.TrackSlotMap(tracks, meta)
		if kind != core.Str(m["kind"]) {
			t.Errorf("slot_map[%d] kind got %q want %q", i, kind, core.Str(m["kind"]))
		}
		want := m["map"].(map[string]interface{})
		for id, no := range want {
			g, ok := got[id]
			if !ok || g.No != int(core.NumOr(no, 0)) {
				t.Errorf("slot_map[%d] %s got %v want %v", i, id, g.No, no)
			}
		}
		how := m["how"].(map[string]interface{})
		for id, h := range how {
			if core.Str(got[id].How) != core.Str(h) {
				t.Errorf("slot_map[%d] %s how got %q want %q", i, id, core.Str(got[id].How), core.Str(h))
			}
		}
	}
}

func TestParityBodyMentionsAndSongKey(t *testing.T) {
	d := loadParity(t)
	for i, item := range d["body_mentions"].([]interface{}) {
		m := item.(map[string]interface{})
		if got := jobs.BodyMentionsPy(core.Str(m["text"]), core.Str(m["word"])); got != (m["expect"] == true) {
			t.Errorf("body_mentions[%d] got %v want %v", i, got, m["expect"])
		}
	}
	for i, item := range d["song_key"].([]interface{}) {
		m := item.(map[string]interface{})
		if got := core.VerifySongKey(core.Str(m["title"])); got != core.Str(m["expect"]) {
			t.Errorf("song_key[%d] %q got %q want %q", i, core.Str(m["title"]), got, core.Str(m["expect"]))
		}
	}
}
