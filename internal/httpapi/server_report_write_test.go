package httpapi

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// reportFailWriter 模拟客户端断开/底层写入失败：所有 Write 都直接报错，
// 用于覆盖 CSV 行写出与最终 Flush 两条错误路径。
type reportFailWriter struct {
	header http.Header
	status int
	writes int
}

func (w *reportFailWriter) Header() http.Header {
	if w.header == nil {
		w.header = make(http.Header)
	}
	return w.header
}

func (w *reportFailWriter) WriteHeader(status int) { w.status = status }

func (w *reportFailWriter) Write([]byte) (int, error) {
	w.writes++
	return 0, errors.New("connection reset by test")
}

func TestReportCSVWriteFailurePaths(t *testing.T) {
	httpapiEnv(t)
	stubLibrary(t)

	// 小块响应：行数据都留在 32KB 缓冲区，错误发生在最终 Flush。
	small := map[string]any{"id": "report-write-small", "name": "小报告", "path": "/tmp/report-small.flac"}
	if err := saveHTTPTestTracks([]map[string]any{small}, nil); err != nil {
		t.Fatalf("造小曲目失败：%v", err)
	}
	t.Cleanup(func() {
		_ = store.UpdateTracksChange(func(tracks map[string]model.Track, ch *store.Change) {
			ch.DelTrack("report-write-small")
		})
	})
	s := NewServer()
	w := &reportFailWriter{}
	rec := newAdminRequest(http.MethodGet, "/api/report", "")
	s.handleReport(w, rec)
	if w.writes == 0 {
		t.Fatal("小报告最终 Flush 应尝试写入并遇到错误")
	}

	// 大块响应：超过 32KB 缓冲区后 writeCSVRow 中途就返回错误，处理器立即停止，
	// 不再继续遍历和写出后续行。
	big := map[string]any{
		"id": "report-write-big", "name": strings.Repeat("超长曲名", 20000),
		"path": "/tmp/report-big.flac",
		"issues": []any{map[string]any{
			"code": "no_timeline", "level": "high", "detail": strings.Repeat("歌词详情", 10000),
		}},
	}
	if err := saveHTTPTestTracks([]map[string]any{big}, nil); err != nil {
		t.Fatalf("造大曲目失败：%v", err)
	}
	t.Cleanup(func() {
		_ = store.UpdateTracksChange(func(tracks map[string]model.Track, ch *store.Change) {
			ch.DelTrack("report-write-big")
		})
	})
	w2 := &reportFailWriter{}
	s.handleReport(w2, newAdminRequest(http.MethodGet, "/api/report", ""))
	if w2.writes == 0 {
		t.Fatal("大报告写满缓冲区后应触发写入错误并提前退出")
	}
}
