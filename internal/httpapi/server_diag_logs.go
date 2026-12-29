package httpapi

// 诊断类只读接口：运行日志尾读、曲库问题清单导出（CSV）。

import (
	"bufio"
	"bytes"
	"io"
	"net/http"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/httpkit"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// logTailBytes 是诊断页读取的日志尾部窗口。只读尾部而不是整份文件：
// 运行日志可以长到几十 MB，整份 os.ReadFile 会在 NAS 上造成一次明显的内存尖峰。
const logTailBytes = 128 << 10

type logsResponse struct {
	Text string `json:"text"`
}

func (s *Server) logs(r *http.Request) (httpkit.Response, error) {
	return httpkit.Response{Body: logsResponse{Text: tailText(store.LogFile(), logTailBytes, 400)}}, nil
}

func (s *Server) handleReport(w http.ResponseWriter, r *http.Request) {
	if !requireGetOnly(w, r) {
		return
	}
	// 报告是整库诊断导出，含每首曲目的 issue 详情与歌词文件名：只读访客不
	// 能像管理员一样把整库问题清单拉走。
	if GatewayViewer(r) {
		WriteErrC(w, http.StatusForbidden, "viewer_report_denied", "只读访客不能导出诊断报告", nil)
		return
	}
	// 先短时间持有曲库读锁只收集字符串行，释放读锁后再流式写给慢客户端，
	// 避免网络卡顿长期占住 RLock 阻塞扫描/整理提交写库；每行写完检查错误，
	// 客户端断开后立即停止遍历写出。
	rows := make([][]string, 0, 256)
	s.repo().Each(func(t model.Track) {
		var codes, details []string
		for _, is := range t.Issues {
			codes = append(codes, core.Str(is.Extra["label"]))
			details = append(details, is.Detail)
		}
		rows = append(rows, []string{t.Name, t.Album, t.Status,
			strings.Join(codes, " / "), strings.Join(details, "；"), t.LrcName})
	})
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", "attachment; filename=MusicLibDoc-report.csv")
	bw := bufio.NewWriterSize(w, 32<<10)
	if _, err := bw.WriteString("\xEF\xBB\xBF"); err != nil {
		return
	}
	if err := writeCSVRow(bw, []string{"曲目", "专辑", "状态", "问题", "详情", "歌词路径"}); err != nil {
		store.Logf("WARN", "Diagnostic report CSV write failed: "+err.Error())
		return
	}
	for _, row := range rows {
		if err := writeCSVRow(bw, row); err != nil {
			store.Logf("WARN", "Diagnostic report CSV write failed: "+err.Error())
			return
		}
	}
	if err := bw.Flush(); err != nil {
		store.Logf("WARN", "Diagnostic report CSV flush failed: "+err.Error())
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

// writeCSVRow 按行转义写出，避免先把全部行拼成一整份 CSV 字符串；返回写入
// 错误供调用方在客户端断开或底层写入失败时及时停止。
func writeCSVRow(w io.Writer, fields []string) error {
	out := make([]string, len(fields))
	for i := range fields {
		out[i] = csvCell(fields[i])
	}
	_, err := w.Write([]byte(strings.Join(out, ",") + "\n"))
	return err
}
