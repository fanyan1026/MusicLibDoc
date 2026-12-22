package httpapi

// 诊断类只读接口：运行日志尾读、曲库问题清单导出（CSV）。

import (
	"bytes"
	"io"
	"net/http"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// logTailBytes 是诊断页读取的日志尾部窗口。只读尾部而不是整份文件：
// 运行日志可以长到几十 MB，整份 os.ReadFile 会在 NAS 上造成一次明显的内存尖峰。
const logTailBytes = 128 << 10

type logsResponse struct {
	Text string `json:"text"`
}

func (s *Server) handleLogs(w http.ResponseWriter, r *http.Request) {
	WriteJSON(w, 200, logsResponse{Text: tailText(store.LogFile(), logTailBytes, 400)})
}

func (s *Server) handleReport(w http.ResponseWriter, r *http.Request) {
	// 报告是整库诊断导出，含每首曲目的 issue 详情与歌词文件名：只读访客不
	// 能像管理员一样把整库问题清单拉走。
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
	albums, _ := lib["albums"].([]map[string]any)
	for _, al := range albums {
		tracks, _ := al["tracks"].([]interface{})
		for _, tv := range tracks {
			t, ok := tv.(map[string]any)
			if !ok {
				continue
			}
			var codes, details []string
			if iss, ok := t["issues"].([]interface{}); ok {
				for _, iv := range iss {
					if i, ok := iv.(map[string]any); ok {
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

// readTail 读文件最后 max 字节；文件更短时整份返回。
// 截断落在行中间时丢掉残破的首行，保证返回的都是完整日志行。
func readTail(path string, max int64) ([]byte, error) {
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
		// 窗口可能正好落在行首：先看前一个字节是不是换行，是就保留整行；
		// 只有确实从行中间开始时才丢掉残破的首行。
		var prev [1]byte
		atLineStart := false
		if _, err := f.ReadAt(prev[:], off-1); err == nil && prev[0] == '\n' {
			atLineStart = true
		}
		if !atLineStart {
			if i := bytes.IndexByte(buf, '\n'); i >= 0 {
				buf = buf[i+1:]
			} else {
				buf = nil
			}
		}
	}
	return buf, nil
}

// tailText 读取日志尾部并只保留最后 maxLines 行；读失败返回空串。
func tailText(path string, maxBytes int64, maxLines int) string {
	b, err := readTail(path, maxBytes)
	if err != nil {
		return ""
	}
	text := string(b)
	trailing := strings.HasSuffix(text, "\n")
	lines := strings.Split(text, "\n")
	if trailing {
		// 末尾换行会 Split 出一个空元素；先去掉再按「最后 N 行」截断，
		// 否则最后一行永远被空元素占掉。
		lines = lines[:len(lines)-1]
	}
	if maxLines > 0 && len(lines) > maxLines {
		lines = lines[len(lines)-maxLines:]
	}
	out := strings.Join(lines, "\n")
	if trailing && out != "" {
		out += "\n"
	}
	return out
}

// csvCell 防止 CSV 公式注入：Excel/表格软件会把以 = + - @ 或制表符开头的
// 单元格当公式执行；全角 ＝＋－＠ 一并拦截。
func csvCell(s string) string {
	if s != "" {
		if r, _ := utf8.DecodeRuneInString(s); strings.ContainsRune("=+-@\t\r＝＋－＠", r) {
			s = "'" + s
		}
	}
	return "\"" + strings.ReplaceAll(s, "\"", "\"\"") + "\""
}

// writeCSVRow 逐行写出并转义；整库先拼成 [][]string 再写会多占大量内存。
func writeCSVRow(w io.Writer, fields []string) {
	out := make([]string, len(fields))
	for i := range fields {
		out[i] = csvCell(fields[i])
	}
	_, _ = w.Write([]byte(strings.Join(out, ",") + "\n"))
}
