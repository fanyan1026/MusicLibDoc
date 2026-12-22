package jobs

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

func TestJobNoticeFromSnapshot(t *testing.T) {
	notice := jobNoticeFromSnapshot(model.JobSnapshot{
		Status: "done", Kind: "download", Title: "下载歌词",
		Summary: model.NoteParams{
			"scope": "全部曲目", "downloaded": 2, "axis_downloaded": 1, "fixed": 3,
			"formatted": 4, "tagged": 5, "covers": 6, "album_resolved": 7,
			"album_failed": 8, "save_failed": 9, "download_failed": 10,
			"dry_run": true, "error": "boom",
			"failed": []interface{}{
				map[string]any{"reason": "  平台取词失败  "},
				map[string]any{"reason": "没有候选"},
			},
		},
	})
	if notice == nil {
		t.Fatal("非空快照不应返回 nil")
	}
	if notice.Status != "done" || notice.Kind != "download" || notice.Title != "下载歌词" {
		t.Fatalf("任务抬头转换错误：%+v", notice)
	}
	s := notice.Summary
	if s.Scope != "全部曲目" || s.Downloaded != 2 || s.AxisDownloaded != 1 || s.Fixed != 3 ||
		s.Formatted != 4 || s.Tagged != 5 || s.Covers != 6 || s.AlbumResolved != 7 ||
		s.AlbumFailed != 8 || s.SaveFailed != 9 || s.DownloadFailed != 10 {
		t.Fatalf("任务摘要计数转换错误：%+v", s)
	}
	if !s.DryRun || s.Error != "boom" {
		t.Fatalf("dry_run/error 转换错误：%+v", s)
	}
	if s.FailedCount != 2 || s.FirstFailureReason != "平台取词失败" {
		t.Fatalf("失败明细转换错误：%+v", s)
	}
}

func TestJobNoticeFromSnapshotLegacyFailedSlice(t *testing.T) {
	notice := jobNoticeFromSnapshot(model.JobSnapshot{
		Summary: model.NoteParams{"failed": []map[string]any{{"reason": "旧快照原因"}}},
	})
	if notice == nil || notice.Summary.FailedCount != 1 || notice.Summary.FirstFailureReason != "旧快照原因" {
		t.Fatalf("[]map[string]any 形态的失败明细应继续识别：%+v", notice)
	}
	empty := jobNoticeFromSnapshot(model.JobSnapshot{
		Summary: model.NoteParams{"failed": "not-a-list"},
	})
	if empty.Summary.FailedCount != 0 || empty.Summary.FirstFailureReason != "" {
		t.Fatalf("非列表失败明细不应计数：%+v", empty.Summary)
	}
}
