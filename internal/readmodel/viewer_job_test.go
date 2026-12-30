package readmodel

import (
	"encoding/json"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

// 只读访客的任务快照只允许状态字段，日志/结果/路径等敏感信息必须剔除。
func TestViewerJobSnapshotStripsSensitiveFields(t *testing.T) {
	pos := 1
	raw := model.JobSnapshot{
		ID: "j1", Kind: "scan", Status: "running", Progress: 3, Total: 10, Elapsed: 12, QueuePos: &pos,
		Logs:    []model.JobLog{{M: "/vol1/音乐/秘密.flac"}},
		Summary: model.NoteParams{"path": "/vol1/音乐"},
		Events:  []model.JobEvent{{Message: "/vol1/音乐/a.flac"}},
		Message: "扫描 /vol1/音乐", TitleParams: model.NoteParams{"dir": "/vol1/音乐"},
	}
	got := ViewerJobSnapshot(raw)
	rawJSON, _ := json.Marshal(got)
	var gotMap map[string]any
	if err := json.Unmarshal(rawJSON, &gotMap); err != nil {
		t.Fatalf("序列化访客快照失败：%v", err)
	}
	for _, k := range []string{"id", "kind", "status", "progress", "total", "elapsed", "queue_pos"} {
		if _, ok := gotMap[k]; !ok {
			t.Fatalf("访客快照缺少非敏感字段 %s：%#v", k, gotMap)
		}
	}
	for _, k := range []string{"logs", "summary", "events", "message", "path", "title_params"} {
		if _, ok := gotMap[k]; ok {
			t.Fatalf("访客快照泄露敏感字段 %s：%#v", k, gotMap)
		}
	}
	if raw.Message == "" || len(raw.Logs) == 0 {
		t.Fatal("ViewerJobSnapshot 改动了入参")
	}
	if list := ViewerJobList([]model.JobSnapshot{raw}); len(list) != 1 || list[0].ID != "j1" {
		t.Fatalf("批量脱敏结果不对：%#v", list)
	}
	if ViewerJobList(nil) != nil {
		t.Fatal("nil 列表应保持 nil")
	}
}
