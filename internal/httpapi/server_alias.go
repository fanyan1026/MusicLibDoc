package httpapi

// 歌手别名建议：联网查询慢，走后台任务，接口只回 job 快照。

import (
	"net/http"

	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
)

func (s *Server) handleArtistAliasSuggest(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		WriteErrC(w, 405, "method_post_only", "只支持 POST", nil)
		return
	}
	// 联网别名查询最多跑 120 秒，同步接口会被飞牛网关判 504。
	// 改为后台任务：秒回 job 快照，结果通过 /api/job 的 summary 取回。
	j := jobs.StartArtistAliases()
	WriteJSON(w, 200, j.Snapshot())
}
