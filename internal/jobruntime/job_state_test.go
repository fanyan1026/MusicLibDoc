package jobruntime

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

func TestJobStateCarriesPersistedFields(t *testing.T) {
	var st JobState
	if st.Terminal() {
		t.Fatal("零值状态未进入终态")
	}
	st.Status = "running"
	st.Stage = "整理"
	st.Progress = 3
	st.Total = 10
	st.Logs = []model.JobLog{{L: "info", M: "开始"}}
	st.Summary = model.NoteParams{"done": 1}
	if st.Terminal() {
		t.Fatal("running 不应是终态")
	}
	st.Status = string(StateCancelled)
	if !st.Terminal() {
		t.Fatal("cancelled 应为终态")
	}
	if st.Stage != "整理" || st.Progress != 3 || len(st.Logs) != 1 || st.Summary["done"] != 1 {
		t.Fatalf("载体字段保存异常：%+v", st)
	}
}
