package httpapi

// 诊断类只读接口：运行日志尾读、曲库问题清单导出（CSV）。

import (
	"bytes"
	"io"
	"net/http"
	"os"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// logTailBytes 是诊断页读取的日志尾部窗口。只读尾部而不是整份文件：
// 运行日志可以长到几十 MB，整份 os.ReadFile 会在 NAS 上造成一次明显的内存尖峰。
const logTailBytes = 128 << 10

func (s *Server) handleLogs(w http.ResponseWriter, r *http.Request) {
	b, err := readFileTail(store.LogFile(), logTailBytes)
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

// readFileTail 读文件最后 max 字节；文件更短时整份返回。
// 截断落在行中间时丢掉残破的首行，保证返回的都是完整日志行。
func readFileTail(path string, max int64) ([]byte, error) {
	f, err := os.Open(path) // #nosec G304 -- 路径固定为私有数据目录下的运行日志
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	size := st.Size()
	off := int64(0)
	if size > max {
		off = size - max
	}
	if _, err := f.Seek(off, io.SeekStart); err != nil {
		return nil, err
	}
	buf := make([]byte, size-off)
	n, err := io.ReadFull(f, buf)
	if err != nil && err != io.ErrUnexpectedEOF {
		return nil, err
	}
	buf = buf[:n]
	if off > 0 {
		if i := bytes.IndexByte(buf, '\n'); i >= 0 {
			buf = buf[i+1:]
		} else {
			buf = nil
		}
	}
	return buf, nil
}

func (s *Server) handleReport(w http.ResponseWriter, r *http.Request) {
	// 报告是整库诊断导出，含每首曲目的 issue 详情与歌词文件名：只读访客不
	// 能像管理员一样把整库问题清单拉走（r23 P2-07）。
	if GatewayViewer(r) {
		WriteErrC(w, http.StatusForbidden, "viewer_report_denied", "只读访客不能导出诊断报告", nil)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", "attachment; filename=MusicLibDoc-report.csv")
	_, _ = w.Write([]byte("\xEF\xBB\xBF"))
	writeCSVRow(w, []string{"曲目", "专辑", "状态", "问题", "详情", "歌词路径"})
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
			writeCSVRow(w, []string{core.Str(t["name"]), core.Str(al["name"]), core.Str(t["status"]),
				strings.Join(codes, " / "), strings.Join(details, "；"), core.Str(t["lrc_name"])})
		}
	}
}

// writeCSVRow 逐行写：整库先拼成 [][]string 再写会在大库上多占十几 MB 内存。
func writeCSVRow(w io.Writer, fields []string) {
	for i := range fields {
		fields[i] = CSVCell(fields[i])
	}
	_, _ = w.Write([]byte(strings.Join(fields, ",") + "\n"))
}
