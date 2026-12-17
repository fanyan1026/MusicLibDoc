package httpapi

// 下载任务入口：把一批匹配结果交给 jobs 跑，接口本身只回快照。

import (
	"net/http"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
)

func (s *Server) handleDownload(w http.ResponseWriter, r *http.Request) {
	body, ok := ReadBodyOrReject(w, r)
	if !ok {
		return
	}
	title := core.Str(body["title"])
	if title == "" {
		title = "匹配歌词"
	}
	j := jobs.StartDownload(body, title)
	if j == nil {
		WriteErrC(w, 409, "download_busy", "已有下载任务在进行，请等待完成后再试", nil)
		return
	}
	WriteJSON(w, 200, j.Snapshot())
}
