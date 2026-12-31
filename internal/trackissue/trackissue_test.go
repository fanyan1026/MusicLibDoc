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
	Set(nil, nil)
	Drop(nil, "x")
	Add(nil, "x", "high", "", "", nil)
	if RecomputeStatus(nil) != nil {
		t.Fatal("nil 曲目应返回 nil")
	}
	if Extra(model.Issue{Extra: map[string]any{"extra": "bad"}})["k"] != nil {
		t.Fatal("非 map 的 extra 载荷应返回空参数")
	}
}

func TestAddAndRecomputeStatus(t *testing.T) {
	InvalidateRenameCache()
	defer InvalidateRenameCache()

	rec := &model.Track{}
	Add(rec, "lyric_missing", "high", "缺歌词", "补歌词", model.NoteParams{"k": "v"})
	if rec.IssueCount != 1 || rec.Status != "bad" || len(rec.Issues) != 1 {
		t.Fatalf("high 问题应计数并置 bad: %+v", rec)
	}
	if got := rec.Issues[0].Extra["label"]; got != "缺歌词" {
		t.Fatalf("问题标签未写入: %#v", got)
	}
	Add(rec, "lyric_missing", "warn", "仍缺歌词", "补歌词", nil)
	if len(rec.Issues) != 1 || rec.Status != "warn" || rec.IssueCount != 1 {
		t.Fatalf("同码问题应替换并降为 warn: %+v", rec)
	}
	Add(rec, "unknown_code", "info", "提示", "", nil)
	Add(rec, "instrumental", "warn", "纯音乐", "", nil)
	Add(rec, "hidden_item", "high", "隐藏", "", model.NoteParams{"hidden": true})
	Add(rec, "rename_only_item", "high", "仅重命名", "", model.NoteParams{"rename_only": true})
	if rec.IssueCount != 1 || rec.Status != "warn" {
		t.Fatalf("info/instrumental/hidden/未开启重命名开关的问题不应计入: count=%d status=%s", rec.IssueCount, rec.Status)
	}

	rec2 := &model.Track{}
	rec2.Issues = []model.Issue{{Code: "lyric_missing", Level: "warn"}}
	if got := RecomputeStatus(rec2); got.Status != "warn" || got.IssueCount != 1 {
		t.Fatalf("普通 warn 问题状态错误: %+v", got)
	}
	rec3 := &model.Track{}
	rec3.Issues = []model.Issue{}
	if got := RecomputeStatus(rec3); got.Status != "ok" || got.IssueCount != 0 {
		t.Fatalf("无问题应为 ok: %+v", got)
	}
	_ = RenameAudioOn()
	InvalidateRenameCache()
	_ = RenameAudioOn()
}
