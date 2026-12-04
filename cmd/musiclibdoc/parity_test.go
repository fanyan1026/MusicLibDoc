package main

// 等值对照测试：输入与期望值由 1.8.38 的 Python 原实现生成（gen_ref.py）。
// 只校验纯函数（相似度 / 打分 / 名字归一 / 曲目表重合 / 槽位映射 / 版本贴合）。

import (
	"encoding/json"
	"github.com/fanyan1026/MusicLibDoc/internal/albummeta"
	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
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
	for i, item := range d["similarity"].([]interface{}) {
		m := item.(map[string]interface{})
		got := jobs.LyricSimilarityPy(str(m["a"]), str(m["b"]))
		if !near(got, numOr(m["expect"], 0)) {
			t.Errorf("similarity[%d] got %.6f want %.6f", i, got, numOr(m["expect"], 0))
		}
	}
}

func TestParitySim(t *testing.T) {
	d := loadParity(t)
	for i, item := range d["sim"].([]interface{}) {
		m := item.(map[string]interface{})
		if got := pSim(str(m["a"]), str(m["b"])); !near(got, numOr(m["expect"], 0)) {
			t.Errorf("sim[%d] got %.6f want %.6f", i, got, numOr(m["expect"], 0))
		}
		if got := titleSim(str(m["a"]), str(m["b"])); !near(got, numOr(m["title"], 0)) {
			t.Errorf("title_sim[%d] got %.6f want %.6f", i, got, numOr(m["title"], 0))
		}
	}
}

func TestParityScore(t *testing.T) {
	d := loadParity(t)
	for i, item := range d["score"].([]interface{}) {
		m := item.(map[string]interface{})
		cm := m["cand"].(map[string]interface{})
		track := m["track"].(map[string]interface{})
		c := Candidate{Source: str(cm["source"]), ID: str(cm["id"]), Title: str(cm["title"]),
			Artist: str(cm["artist"]), Album: str(cm["album"]), Duration: numOr(cm["duration"], 0)}
		got := scoreCandidatePy(Obj(track), &c)
		if !near(got, numOr(m["expect"], 0)) {
			t.Errorf("score[%d] got %.2f want %.2f", i, got, numOr(m["expect"], 0))
		}
	}
}

func TestParityAlbumName(t *testing.T) {
	d := loadParity(t)
	for i, item := range d["album_key"].([]interface{}) {
		m := item.(map[string]interface{})
		name := str(m["name"])
		if got := albummeta.AlbumMetaKey(name); got != str(m["key"]) {
			t.Errorf("album_key[%d] %q got %q want %q", i, name, got, str(m["key"]))
		}
		if got := scan.CleanAlbumName(name); got != str(m["clean"]) {
			t.Errorf("clean[%d] %q got %q want %q", i, name, got, str(m["clean"]))
		}
	}
}

func TestParityOverlap(t *testing.T) {
	d := loadParity(t)
	for i, item := range d["overlap"].([]interface{}) {
		m := item.(map[string]interface{})
		var loc, rem []string
		for _, x := range m["local"].([]interface{}) {
			loc = append(loc, str(x))
		}
		for _, x := range m["remote"].([]interface{}) {
			rem = append(rem, str(x))
		}
		hit, lr, rr := albummeta.OverlapTitles(loc, rem)
		if hit != int(numOr(m["hit"], 0)) || !near(lr, numOr(m["loc_rate"], 0)) || !near(rr, numOr(m["rem_rate"], 0)) {
			t.Errorf("overlap[%d] got (%d,%.3f,%.3f) want (%d,%.3f,%.3f)", i, hit, lr, rr,
				int(numOr(m["hit"], 0)), numOr(m["loc_rate"], 0), numOr(m["rem_rate"], 0))
		}
	}
}

func objList(v interface{}) []Obj {
	var out []Obj
	if list, ok := v.([]interface{}); ok {
		for _, x := range list {
			if m, ok := x.(map[string]interface{}); ok {
				out = append(out, Obj(m))
			}
		}
	}
	return out
}

func TestParitySlotMap(t *testing.T) {
	d := loadParity(t)
	for i, item := range d["slot_map"].([]interface{}) {
		m := item.(map[string]interface{})
		tracks := objList(m["tracks"])
		meta := Obj(m["meta"].(map[string]interface{}))
		got, kind := albummeta.TrackSlotMap(tracks, meta)
		if kind != str(m["kind"]) {
			t.Errorf("slot_map[%d] kind got %q want %q", i, kind, str(m["kind"]))
		}
		want := m["map"].(map[string]interface{})
		for id, no := range want {
			g, ok := got[id]
			if !ok || int(numOr(g["no"], 0)) != int(numOr(no, 0)) {
				t.Errorf("slot_map[%d] %s got %v want %v", i, id, g["no"], no)
			}
		}
		how := m["how"].(map[string]interface{})
		for id, h := range how {
			if str(got[id]["how"]) != str(h) {
				t.Errorf("slot_map[%d] %s how got %q want %q", i, id, str(got[id]["how"]), str(h))
			}
		}
	}
}

func TestParityVersionFit(t *testing.T) {
	d := loadParity(t)
	for i, item := range d["version_fit"].([]interface{}) {
		m := item.(map[string]interface{})
		tracks := objList(m["tracks"])
		meta := Obj(m["meta"].(map[string]interface{}))
		fit := albummeta.VersionFit(tracks, meta, 3.0, 0.04)
		if str(fit["kind"]) != str(m["kind"]) {
			t.Errorf("version_fit[%d] kind got %q want %q", i, str(fit["kind"]), str(m["kind"]))
		}
		if int(numOr(fit["mapped"], 0)) != int(numOr(m["mapped"], 0)) {
			t.Errorf("version_fit[%d] mapped got %v want %v", i, fit["mapped"], m["mapped"])
		}
		if ok, _ := fit["order_ok"].(bool); ok != (m["order_ok"] == true) {
			t.Errorf("version_fit[%d] order_ok got %v want %v", i, ok, m["order_ok"])
		}
		if int(numOr(fit["prefix"], 0)) != int(numOr(m["prefix"], 0)) {
			t.Errorf("version_fit[%d] prefix got %v want %v", i, fit["prefix"], m["prefix"])
		}
	}
}

func TestParityBodyMentionsAndSongKey(t *testing.T) {
	d := loadParity(t)
	for i, item := range d["body_mentions"].([]interface{}) {
		m := item.(map[string]interface{})
		if got := jobs.BodyMentionsPy(str(m["text"]), str(m["word"])); got != (m["expect"] == true) {
			t.Errorf("body_mentions[%d] got %v want %v", i, got, m["expect"])
		}
	}
	for i, item := range d["song_key"].([]interface{}) {
		m := item.(map[string]interface{})
		if got := jobs.VerifySongKey(str(m["title"])); got != str(m["expect"]) {
			t.Errorf("song_key[%d] %q got %q want %q", i, str(m["title"]), got, str(m["expect"]))
		}
	}
}
