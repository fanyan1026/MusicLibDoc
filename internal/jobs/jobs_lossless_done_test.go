package jobs

// 收尾状态回归：没有活干时也必须把任务置 done，否则前端会一直转圈、
// 槽位也要等到 finish 才释放。早期实现只写了 stage/summary，漏了 SetStatus。

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/avio"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/library"
)

func TestRunLosslessMarksDoneWhenNothingToDo(t *testing.T) {
	tempLibrary(t)
	// 这一段只验证收尾状态，不真的解码音频；本机没装 ffmpeg 时整段跳过，
	// 免得把一个与编解码器无关的断言绑到环境上。
	if avio.FindFFmpeg() == "" {
		t.Skip("本机没有 ffmpeg，跳过收尾状态测试")
	}

	dir := t.TempDir()
	flac := writeFake(t, dir, "a.flac")
	if err := library.Tracks.SaveBatch([]core.Obj{
		{"id": "a", "path": flac, "lossless": core.Obj{"level": "ok", "sig": audioSig(flac, nil)}},
	}, nil); err != nil {
		t.Fatalf("写库失败：%v", err)
	}

	j := Default.NewJob("t", "lossless")
	runLossless(j, false, 0)
	if got := j.GetStatus(); got != "done" {
		t.Fatalf("没有待检测曲目时任务应收尾为 done，实际 %s", got)
	}
	sum, _ := j.Snapshot()["summary"].(core.Obj)
	if got := core.NumOr(sum["total"], -1); got != 0 {
		t.Fatalf("summary.total 应为 0，实际 %v", got)
	}
}
