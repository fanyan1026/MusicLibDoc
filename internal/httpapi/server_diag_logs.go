package httpapi

// 诊断类只读接口：运行日志尾读、曲库问题清单导出（CSV）。

import (
	"net/http"
	"os"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func (s *Server) handleLogs(w http.ResponseWriter, r *http.Request) {
	b, err := os.ReadFile(store.LogFile())
	if err != nil {
		WriteJSON(w, 200, core.Obj{"text": ""})
		return
	}
	lines := strings.Split(string(b), "\n")
	if len(lines) > 400 {
		lines = lines[len(lines)-400:]
	}
	WriteJSON(w, 200, core.Obj{"text": strings.Join(lines, "\n")})
}

func (s *Server) handleReport(w http.ResponseWriter, r *http.Request) {
	rows := [][]string{{"曲目", "专辑", "状态", "问题", "详情", "歌词路径"}}
	lib := scan.LibraryCache.Get()
	// 缓存为空 / builder 未注入时 albums 可能是 nil，直接断言会 panic。
	albums, _ := lib["albums"].([]core.Obj)
	for _, al := range albums {
		tracks, _ := al["tracks"].([]interface{})
		for _, tv := range tracks {
			t, ok := tv.(core.Obj)
			if !ok {
				continue
			}
			var codes, details []string
			if iss, ok := t["issues"].([]interface{}); ok {
				for _, iv := range iss {
					if i, ok := iv.(core.Obj); ok {
						codes = append(codes, core.Str(i["label"]))
						details = append(details, core.Str(i["detail"]))
					}
				}
			}
			rows = append(rows, []string{core.Str(t["name"]), core.Str(al["name"]), core.Str(t["status"]),
				strings.Join(codes, " / "), strings.Join(details, "；"), core.Str(t["lrc_name"])})
		}
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", "attachment; filename=MusicLibDoc-report.csv")
	_, _ = w.Write([]byte("\xEF\xBB\xBF"))
	for _, r := range rows {
		for i := range r {
			r[i] = CSVCell(r[i])
		}
		_, _ = w.Write([]byte(strings.Join(r, ",") + "\n"))
	}
}
