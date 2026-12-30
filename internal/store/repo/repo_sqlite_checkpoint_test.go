package repo

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
)

func TestScanCheckpointLifecycle(t *testing.T) {
	withRepo(t, "")
	if rows, err := BeginScanCheckpoint("fp1", 3); err != nil || len(rows) != 0 {
		t.Fatalf("新建断点失败: rows=%v err=%v", rows, err)
	}
	items := []ScanCheckpointTrack{
		{Path: "/a.flac", Rec: codec.TrackFromObj(map[string]any{"id": "a", "title": "甲"}), AliasFrom: "旧名"},
		{Path: "/b.flac", Rec: codec.TrackFromObj(map[string]any{"id": "b"}), AliasFrom: ""},
	}
	if err := AppendScanCheckpointTracks("fp1", items); err != nil {
		t.Fatalf("写断点失败: %v", err)
	}
	// 旧任务的延迟写入不能污染新指纹。
	if err := AppendScanCheckpointTracks("other", []ScanCheckpointTrack{{Path: "/c.flac", Rec: codec.TrackFromObj(map[string]any{"id": "c"})}}); err != nil {
		t.Fatalf("忽略旧指纹写入不应报错: %v", err)
	}
	rows, err := BeginScanCheckpoint("fp1", 5)
	if err != nil || len(rows) != 2 {
		t.Fatalf("恢复断点应得 2 条: rows=%v err=%v", rows, err)
	}
	if rows[0].AliasFrom != "旧名" || rows[0].Rec.Title != "甲" {
		t.Fatalf("恢复的记录内容不符: %+v", rows[0])
	}
	// 指纹变化必须清空旧断点，重新开始。
	if rows, err := BeginScanCheckpoint("fp2", 1); err != nil || len(rows) != 0 {
		t.Fatalf("指纹变化应重置断点: rows=%v err=%v", rows, err)
	}
	if err := AppendScanCheckpointTracks("fp1", items); err != nil {
		t.Fatalf("指纹不匹配写入不应报错: %v", err)
	}
	if rows, _ := BeginScanCheckpoint("fp2", 1); len(rows) != 0 {
		t.Fatalf("旧指纹写入后新断点仍应为空: rows=%v", rows)
	}
	if err := ClearScanCheckpoint(); err != nil {
		t.Fatalf("清理断点失败: %v", err)
	}
	if rows, _ := BeginScanCheckpoint("fp2", 1); len(rows) != 0 {
		t.Fatalf("清理后不应恢复旧记录: rows=%v", rows)
	}
}

func TestScanCheckpointJSONModeNoop(t *testing.T) {
	withRepo(t, "json")
	if err := AppendScanCheckpointTracks("fp", []ScanCheckpointTrack{{Path: "/a.flac", Rec: codec.TrackFromObj(map[string]any{"id": "a"})}}); err != nil {
		t.Fatalf("JSON 模式应静默忽略: %v", err)
	}
	if rows, err := BeginScanCheckpoint("fp", 1); err != nil || len(rows) != 0 {
		t.Fatalf("JSON 模式不应提供断点: rows=%v err=%v", rows, err)
	}
	if err := ClearScanCheckpoint(); err != nil {
		t.Fatalf("JSON 模式清理不应报错: %v", err)
	}
}
